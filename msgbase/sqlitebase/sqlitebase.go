// Package sqlitebase implements msgbase.Base on SQLite, in the format of
// docs/msgbase-spec.md, using GORM with a pure-Go SQLite driver (no cgo).
//
// The schema is created from the spec's own SQL (migrations/), not by
// GORM's AutoMigrate: editors depend on the exact layout.
package sqlitebase

import (
	"embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/uncleeugene/motoss/msgbase"
)

const (
	// ApplicationID identifies the file as an FTN message base ("FTNB").
	ApplicationID = 0x46544E42
	// FormatMajor and FormatMinor are the format version this package
	// writes.
	FormatMajor = 1
	FormatMinor = 1
)

//go:embed migrations/*.sql
var migrations embed.FS

// minorMigrations bring a base of format 1.x up to the next minor version:
// minorMigrations[n] is from 1.n to 1.n+1.
var minorMigrations = []string{"migrations/0002_format_1_1.sql"}

var (
	// ErrNotMsgBase is returned for a SQLite file that is not a message base.
	ErrNotMsgBase = errors.New("sqlitebase: not an FTN message base")
	// ErrUnsupportedVersion is returned for a base of a newer major format.
	ErrUnsupportedVersion = errors.New("sqlitebase: message base format is newer than this program")
)

// Options for Open.
type Options struct {
	// Create makes a new base if the file does not exist.
	Create bool
	// SystemAddress and CreatedBy go into the meta table of a new base.
	SystemAddress string
	CreatedBy     string
	// FTS, if set, keeps the full-text index of the spec (Section 5.6):
	// the tosser's job. It gives each message's text; FTSVersion names the
	// way it does, and the index is built again when that changes.
	// Editors leave it nil.
	FTS        msgbase.IndexText
	FTSVersion string
}

// Base is a message base in a SQLite file.
type Base struct {
	db   *gorm.DB
	inTx bool
	fts  *ftsEnabled // nil: the index is not kept here
}

var _ msgbase.Base = (*Base)(nil)

// dsn builds the driver's connection string: every connection gets
// foreign keys (required by the spec), a busy timeout, and BEGIN IMMEDIATE
// for transactions, so that the tosser and an editor writing at the same
// time wait for each other instead of failing with SQLITE_BUSY.
func dsn(path string) string {
	q := url.Values{}
	q.Add("_pragma", "foreign_keys(1)")
	q.Add("_pragma", "busy_timeout(5000)")
	q.Set("_txlock", "immediate")
	u := url.URL{Scheme: "file", Opaque: (&url.URL{Path: path}).EscapedPath(), RawQuery: q.Encode()}
	return u.String()
}

// Open opens the message base at path.
func Open(path string, opts Options) (*Base, error) {
	_, statErr := os.Stat(path)
	isNew := errors.Is(statErr, os.ErrNotExist)
	if isNew && !opts.Create {
		return nil, fmt.Errorf("sqlitebase: %s: %w", path, os.ErrNotExist)
	}
	db, err := gorm.Open(sqlite.Open(dsn(path)), &gorm.Config{
		Logger:                 logger.Default.LogMode(logger.Silent),
		SkipDefaultTransaction: true, // our writes choose their transactions
	})
	if err != nil {
		return nil, err
	}
	b := &Base{db: db}
	if isNew {
		err = b.create(opts)
	} else {
		err = b.check()
	}
	if err == nil && opts.FTS != nil {
		b.fts = &ftsEnabled{text: opts.FTS, version: opts.FTSVersion}
		err = b.ensureFTS()
	}
	if err != nil {
		b.Close()
		if isNew {
			os.Remove(path)
			os.Remove(path + "-wal")
			os.Remove(path + "-shm")
		}
		return nil, err
	}
	return b, nil
}

func (b *Base) create(opts Options) error {
	ddl, err := migrations.ReadFile("migrations/0001_format_1_0.sql")
	if err != nil {
		return err
	}
	// auto_vacuum only takes effect before the first table exists, on the
	// same connection: run the whole creation on one connection.
	return b.db.Connection(func(c *gorm.DB) error {
		for _, p := range []string{"PRAGMA auto_vacuum = INCREMENTAL", "PRAGMA journal_mode = WAL"} {
			if err := c.Exec(p).Error; err != nil {
				return err
			}
		}
		return c.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec(string(ddl)).Error; err != nil {
				return err
			}
			for _, m := range minorMigrations {
				more, err := migrations.ReadFile(m)
				if err != nil {
					return err
				}
				if err := tx.Exec(string(more)).Error; err != nil {
					return err
				}
			}
			if err := tx.Exec(fmt.Sprintf("PRAGMA application_id = %d", ApplicationID)).Error; err != nil {
				return err
			}
			if err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", FormatMajor)).Error; err != nil {
				return err
			}
			createdBy := opts.CreatedBy
			if createdBy == "" {
				createdBy = "motoss"
			}
			meta := []metaRow{
				{"format", fmt.Sprintf("%d.%d", FormatMajor, FormatMinor)},
				{"created_by", createdBy},
				{"system_address", opts.SystemAddress},
			}
			return tx.Create(&meta).Error
		})
	})
}

func (b *Base) check() error {
	var appID, version int64
	if err := b.db.Raw("PRAGMA application_id").Scan(&appID).Error; err != nil {
		return err
	}
	if appID != ApplicationID {
		return ErrNotMsgBase
	}
	if err := b.db.Raw("PRAGMA user_version").Scan(&version).Error; err != nil {
		return err
	}
	if version > FormatMajor {
		return fmt.Errorf("%w (format %d, supported %d)", ErrUnsupportedVersion, version, FormatMajor)
	}
	return b.upgrade()
}

// upgrade brings a base of an older minor version up to FormatMinor, in
// one transaction (spec, Section 10). An index that is already there (made
// by hand, say) is kept. A base that cannot be written stays as it is:
// readers can use it, and the next writer upgrades it.
func (b *Base) upgrade() error {
	format, err := b.Meta("format")
	if err != nil {
		return err
	}
	var major, minor int
	if _, err := fmt.Sscanf(format, "%d.%d", &major, &minor); err != nil || major != FormatMajor || minor >= FormatMinor {
		return nil
	}
	err = b.db.Transaction(func(tx *gorm.DB) error {
		for _, m := range minorMigrations[minor:FormatMinor] {
			ddl, err := migrations.ReadFile(m)
			if err != nil {
				return err
			}
			for _, stmt := range strings.Split(string(ddl), "\n") {
				stmt = strings.TrimSpace(stmt)
				if stmt == "" || strings.HasPrefix(stmt, "--") {
					continue
				}
				if f := strings.Fields(stmt); len(f) > 2 && f[0] == "CREATE" && f[1] == "INDEX" {
					var n int64
					if err := tx.Raw(`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, f[2]).Scan(&n).Error; err != nil {
						return err
					}
					if n > 0 {
						continue
					}
				}
				if err := tx.Exec(stmt).Error; err != nil {
					return err
				}
			}
		}
		return tx.Model(&metaRow{}).Where("key = ?", "format").
			Update("value", fmt.Sprintf("%d.%d", FormatMajor, FormatMinor)).Error
	})
	if err != nil && isReadOnly(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("sqlitebase: upgrading the base from format %s: %w", format, err)
	}
	return nil
}

// isReadOnly reports whether err says the base cannot be written.
func isReadOnly(err error) bool {
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "readonly") || strings.Contains(s, "read-only") || strings.Contains(s, "read only")
}

// Meta returns a value of the meta table ("" if absent).
func (b *Base) Meta(key string) (string, error) {
	var row metaRow
	err := b.db.Where("key = ?", key).Limit(1).Find(&row).Error
	return row.Value, err
}

// Close closes the database.
func (b *Base) Close() error {
	if b.inTx {
		return nil
	}
	sqlDB, err := b.db.DB()
	if err != nil {
		return err
	}
	return sqlDB.Close()
}

// Update runs fn in one BEGIN IMMEDIATE transaction.
func (b *Base) Update(fn func(msgbase.Base) error) error {
	if b.inTx {
		return fn(b)
	}
	return b.db.Transaction(func(tx *gorm.DB) error {
		return fn(&Base{db: tx, inTx: true, fts: b.fts})
	})
}

// write runs fn in a transaction unless one is already open.
func (b *Base) write(fn func(tx *Base) error) error {
	return b.Update(func(mb msgbase.Base) error { return fn(mb.(*Base)) })
}

func notFound(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return msgbase.ErrNotFound
	}
	return err
}

// ---- areas -----------------------------------------------------------------

func (b *Base) Areas() ([]msgbase.Area, error) {
	var rows []areaRow
	if err := b.db.Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]msgbase.Area, len(rows))
	for i, r := range rows {
		out[i] = r.toArea()
	}
	return out, nil
}

func (b *Base) Area(tag string) (msgbase.Area, error) {
	var r areaRow
	// The tag column is COLLATE NOCASE, so = compares case-insensitively.
	if err := b.db.Where("tag = ?", tag).Take(&r).Error; err != nil {
		return msgbase.Area{}, notFound(err)
	}
	return r.toArea(), nil
}

func (b *Base) CreateArea(a *msgbase.Area) error {
	if a.CreatedAt.IsZero() {
		a.CreatedAt = time.Now()
	}
	r := areaFrom(a)
	if err := b.db.Create(&r).Error; err != nil {
		return err
	}
	a.ID = r.ID
	return nil
}

func (b *Base) UpdateArea(a *msgbase.Area) error {
	r := areaFrom(a)
	res := b.db.Model(&areaRow{}).Where("id = ?", a.ID).Select("*").Omit("id", "created_at").Updates(&r)
	if res.Error == nil && res.RowsAffected == 0 {
		return msgbase.ErrNotFound
	}
	return res.Error
}

// DeleteArea removes an area with all its messages, flags and last-read
// positions (foreign keys cascade).
func (b *Base) DeleteArea(id int64) error {
	return b.write(func(tx *Base) error {
		if err := tx.ftsRemoveWhere(`area_id = ?`, id); err != nil {
			return err
		}
		res := tx.db.Delete(&areaRow{}, id)
		if res.Error == nil && res.RowsAffected == 0 {
			return msgbase.ErrNotFound
		}
		return res.Error
	})
}

// ---- messages --------------------------------------------------------------

func (b *Base) Add(m *msgbase.Message) error {
	if m.AreaID == 0 {
		return errors.New("sqlitebase: message without area")
	}
	if m.State == "" {
		m.State = msgbase.Received
	}
	if m.ArrivedAt.IsZero() {
		m.ArrivedAt = time.Now()
	}
	return b.write(func(tx *Base) error {
		r := messageFrom(m)
		if err := tx.db.Create(&r).Error; err != nil {
			return err
		}
		m.ID = r.ID
		if err := tx.linkThread(m); err != nil {
			return err
		}
		return tx.ftsAdd(m)
	})
}

// linkThread connects a message with its thread: to the message it
// replies to, and earlier replies to it that arrived first.
func (b *Base) linkThread(m *msgbase.Message) error {
	if m.Reply != "" {
		var parent int64
		err := b.db.Model(&messageRow{}).Select("id").
			Where("area_id = ? AND msgid = ? AND id <> ?", m.AreaID, m.Reply, m.ID).
			Order("id").Limit(1).Scan(&parent).Error
		if err != nil {
			return err
		}
		if parent != 0 {
			if err := b.db.Model(&messageRow{}).Where("id = ?", m.ID).Update("reply_to_id", parent).Error; err != nil {
				return err
			}
			m.ReplyToID = parent
		}
	}
	if m.MsgID != "" {
		return b.db.Model(&messageRow{}).
			Where("area_id = ? AND reply = ? AND reply_to_id IS NULL AND id <> ?", m.AreaID, m.MsgID, m.ID).
			Update("reply_to_id", m.ID).Error
	}
	return nil
}

func (b *Base) Get(id int64) (*msgbase.Message, error) {
	var r messageRow
	if err := b.db.Take(&r, id).Error; err != nil {
		return nil, notFound(err)
	}
	m := r.toMessage()
	return &m, nil
}

func (b *Base) IDs(areaID int64) ([]int64, error) {
	var ids []int64
	err := b.db.Model(&messageRow{}).Where("area_id = ?", areaID).Order("id").Pluck("id", &ids).Error
	return ids, err
}

func (b *Base) List(areaID int64, offset, limit int) ([]msgbase.Summary, error) {
	var rows []messageRow
	q := b.db.Select("id", "from_name", "to_name", "subject", "written_at", "charset", "attr").
		Where("area_id = ?", areaID).Order("id").Offset(offset)
	if limit > 0 {
		q = q.Limit(limit)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]msgbase.Summary, len(rows))
	for i, r := range rows {
		out[i] = msgbase.Summary{ID: r.ID, From: r.FromName, To: r.ToName, Subject: r.Subject,
			WrittenAt: unixTime(r.WrittenAt), Charset: str(r.Charset), Attr: uint16(r.Attr)}
	}
	return out, nil
}

func (b *Base) Count(areaID int64) (int, error) {
	var n int64
	err := b.db.Model(&messageRow{}).Where("area_id = ?", areaID).Count(&n).Error
	return int(n), err
}

func (b *Base) Replies(id int64) ([]int64, error) {
	var ids []int64
	err := b.db.Model(&messageRow{}).Where("reply_to_id = ?", id).Order("id").Pluck("id", &ids).Error
	return ids, err
}

func (b *Base) Delete(id int64) error {
	return b.write(func(tx *Base) error {
		if err := tx.ftsRemove(id); err != nil {
			return err
		}
		res := tx.db.Delete(&messageRow{}, id)
		if res.Error == nil && res.RowsAffected == 0 {
			return msgbase.ErrNotFound
		}
		return res.Error
	})
}

func (b *Base) SetAttr(id int64, attr uint16) error {
	res := b.db.Model(&messageRow{}).Where("id = ?", id).Update("attr", attr)
	if res.Error == nil && res.RowsAffected == 0 {
		return msgbase.ErrNotFound
	}
	return res.Error
}

// UpdateLocal replaces the editable fields of a message that has not been
// exported yet.
func (b *Base) UpdateLocal(m *msgbase.Message) error {
	return b.write(func(tx *Base) error {
		r := messageFrom(m)
		res := tx.db.Model(&messageRow{}).Where("id = ? AND state = ?", m.ID, string(msgbase.LocalNew)).
			Select("from_name", "to_name", "subject", "orig_addr", "dest_addr", "written_at", "tz_offset",
				"attr", "text", "charset", "msgid", "reply", "reply_to_id").
			Updates(&r)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			if _, err := tx.Get(m.ID); err != nil {
				return err
			}
			return msgbase.ErrNotLocal
		}
		return tx.linkThread(m)
	})
}

func (b *Base) ForRescan(areaID int64, count int, since time.Time) ([]msgbase.Message, error) {
	q := b.db.Where("area_id = ? AND state <> ?", areaID, string(msgbase.LocalNew))
	if !since.IsZero() {
		q = q.Where("arrived_at >= ?", since.Unix())
	}
	var rows []messageRow
	if count > 0 {
		// The newest count, returned oldest first.
		if err := q.Order("id DESC").Limit(count).Find(&rows).Error; err != nil {
			return nil, err
		}
		for i, j := 0, len(rows)-1; i < j; i, j = i+1, j-1 {
			rows[i], rows[j] = rows[j], rows[i]
		}
	} else if err := q.Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]msgbase.Message, len(rows))
	for i, r := range rows {
		out[i] = r.toMessage()
	}
	return out, nil
}

func (b *Base) Pending() ([]msgbase.Message, error) {
	var rows []messageRow
	if err := b.db.Where("state = ?", string(msgbase.LocalNew)).Order("id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]msgbase.Message, len(rows))
	for i, r := range rows {
		out[i] = r.toMessage()
	}
	return out, nil
}

func (b *Base) MarkExported(ids []int64, at time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	return b.write(func(tx *Base) error {
		var rows []messageRow
		if tx.fts != nil {
			if err := tx.db.Where("id IN ? AND state = ?", ids, string(msgbase.LocalNew)).Find(&rows).Error; err != nil {
				return err
			}
		}
		err := tx.db.Model(&messageRow{}).Where("id IN ? AND state = ?", ids, string(msgbase.LocalNew)).
			Updates(map[string]any{"state": string(msgbase.Exported), "exported_at": at.Unix()}).Error
		if err != nil {
			return err
		}
		// Written here and now sent: into the index (spec Section 5.6).
		for _, r := range rows {
			m := r.toMessage()
			m.State = msgbase.Exported
			if err := tx.ftsAdd(&m); err != nil {
				return err
			}
		}
		return nil
	})
}

// ---- read state ------------------------------------------------------------

func (b *Base) Flags(reader string, id int64) (uint32, error) {
	var f int64
	err := b.db.Model(&flagRow{}).Select("flags").Where("reader = ? AND message_id = ?", reader, id).Scan(&f).Error
	return uint32(f), err
}

func (b *Base) SetFlags(reader string, id int64, set, clear uint32) error {
	now := time.Now().Unix()
	readNow := any(nil)
	if set&msgbase.FlagRead != 0 {
		readNow = now
	}
	// Bits this program does not know are kept (spec 5.5).
	return b.db.Exec(`
		INSERT INTO message_flags (reader, message_id, flags, read_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (reader, message_id) DO UPDATE
		SET flags = (flags | ?) & ~?,
		    read_at = CASE WHEN ? & 1 THEN NULL ELSE coalesce(read_at, excluded.read_at) END`,
		reader, id, int64(set&^clear), readNow, int64(set), int64(clear), int64(clear)).Error
}

// Unread counts the messages of an area without the read flag (spec 7).
func (b *Base) Unread(reader string, areaID int64) (int, error) {
	var n int64
	err := b.db.Raw(`
		SELECT count(*) FROM messages m
		LEFT JOIN message_flags f ON f.message_id = m.id AND f.reader = ?
		WHERE m.area_id = ? AND coalesce(f.flags, 0) & 1 = 0`, reader, areaID).Scan(&n).Error
	return int(n), err
}

func (b *Base) MarkAreaRead(reader string, areaID int64) error {
	return b.write(func(tx *Base) error {
		err := tx.db.Exec(`
			INSERT INTO message_flags (reader, message_id, flags, read_at)
			SELECT ?, id, 1, ? FROM messages WHERE area_id = ?
			ON CONFLICT (reader, message_id) DO UPDATE
			SET flags = flags | 1, read_at = coalesce(read_at, excluded.read_at)`,
			reader, time.Now().Unix(), areaID).Error
		if err != nil {
			return err
		}
		var newest int64
		if err := tx.db.Model(&messageRow{}).Select("coalesce(max(id), 0)").Where("area_id = ?", areaID).Scan(&newest).Error; err != nil {
			return err
		}
		if newest == 0 {
			return nil
		}
		return tx.SetLastRead(reader, areaID, newest)
	})
}

func (b *Base) LastRead(reader string, areaID int64) (msgbase.LastRead, error) {
	var r lastreadRow
	err := b.db.Where("reader = ? AND area_id = ?", reader, areaID).Limit(1).Find(&r).Error
	return msgbase.LastRead{LastID: r.LastID, HighID: r.HighID}, err
}

func (b *Base) SetLastRead(reader string, areaID, id int64) error {
	return b.db.Exec(`
		INSERT INTO lastread (reader, area_id, last_id, high_id) VALUES (?, ?, ?, ?)
		ON CONFLICT (reader, area_id) DO UPDATE
		SET last_id = excluded.last_id, high_id = max(high_id, excluded.high_id)`,
		reader, areaID, id, id).Error
}

// ---- maintenance -----------------------------------------------------------

// Purge removes the messages of an area that arrived before rule.Before
// (sparing the newest rule.Keep), and the oldest beyond rule.MaxCount. It
// then returns the freed pages to the file system.
func (b *Base) Purge(areaID int64, rule msgbase.PurgeRule) (int, error) {
	var removed int64
	err := b.write(func(tx *Base) error {
		if !rule.Before.IsZero() {
			const cond = `area_id = ? AND arrived_at < ?
				AND id NOT IN (SELECT id FROM messages WHERE area_id = ? ORDER BY id DESC LIMIT ?)`
			if err := tx.ftsRemoveWhere(cond, areaID, rule.Before.Unix(), areaID, rule.Keep); err != nil {
				return err
			}
			res := tx.db.Exec(`DELETE FROM messages WHERE `+cond,
				areaID, rule.Before.Unix(), areaID, rule.Keep)
			if res.Error != nil {
				return res.Error
			}
			removed += res.RowsAffected
		}
		if rule.MaxCount > 0 {
			const cond = `area_id = ?
				AND id NOT IN (SELECT id FROM messages WHERE area_id = ? ORDER BY id DESC LIMIT ?)`
			if err := tx.ftsRemoveWhere(cond, areaID, areaID, rule.MaxCount); err != nil {
				return err
			}
			res := tx.db.Exec(`DELETE FROM messages WHERE `+cond,
				areaID, areaID, rule.MaxCount)
			if res.Error != nil {
				return res.Error
			}
			removed += res.RowsAffected
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if removed > 0 && !b.inTx {
		err = b.db.Exec("PRAGMA incremental_vacuum").Error
	}
	return int(removed), err
}
