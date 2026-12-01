package sqlitebase

import (
	"fmt"

	"github.com/uncleeugene/motoss/msgbase"
)

// The full-text index of the spec (Section 5.6): a contentless FTS5 table
// that editors search. The tosser keeps it, in the same transactions as
// the messages: received mail when it is stored, mail written here when it
// is exported, and removed messages are taken out.
//
// A contentless table forgets the text it indexed, and taking a message
// out needs that exact text again, or the index is damaged. So a private
// table records which messages are indexed and with which area charset,
// and the index is built again whenever the way text is made changes
// (FTSVersion).

const ftsDDL = `
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
    subject, from_name, to_name, body,
    content = '', tokenize = 'unicode61 remove_diacritics 2'
);
CREATE TABLE IF NOT EXISTS x_motoss_fts (
    id           INTEGER PRIMARY KEY,
    area_charset TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS x_motoss_fts_meta (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
) WITHOUT ROWID;
`

// ftsBatch is how many messages one transaction indexes while building:
// short transactions let editors write meanwhile.
const ftsBatch = 500

// ftsEnabled is the index's setup, shared by a Base and its transactions.
type ftsEnabled struct {
	text    msgbase.IndexText
	version string
}

// ensureFTS creates the index if needed, builds it again if it was made
// another way, and indexes the messages it lacks (written by an older
// motoss, or exported by another program). meta.fts says "1" once it is
// complete.
func (b *Base) ensureFTS() error {
	for _, stmt := range []string{ftsDDL} {
		if err := b.db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("sqlitebase: full-text index: %w", err)
		}
	}
	var have string
	b.db.Raw(`SELECT value FROM x_motoss_fts_meta WHERE key = 'version'`).Scan(&have)
	if have != b.fts.version {
		err := b.write(func(tx *Base) error {
			for _, stmt := range []string{
				`INSERT INTO messages_fts(messages_fts) VALUES ('delete-all')`,
				`DELETE FROM x_motoss_fts`,
				`DELETE FROM meta WHERE key = 'fts'`,
			} {
				if err := tx.db.Exec(stmt).Error; err != nil {
					return err
				}
			}
			return tx.db.Exec(`INSERT INTO x_motoss_fts_meta (key, value) VALUES ('version', ?)
				ON CONFLICT (key) DO UPDATE SET value = excluded.value`, b.fts.version).Error
		})
		if err != nil {
			return fmt.Errorf("sqlitebase: full-text index: %w", err)
		}
	}
	for {
		var ids []int64
		err := b.db.Raw(`SELECT id FROM messages m WHERE state <> 'local'
			AND NOT EXISTS (SELECT 1 FROM x_motoss_fts x WHERE x.id = m.id)
			ORDER BY id LIMIT ?`, ftsBatch).Scan(&ids).Error
		if err != nil {
			return err
		}
		if len(ids) == 0 {
			break
		}
		err = b.write(func(tx *Base) error {
			var rows []messageRow
			if err := tx.db.Where("id IN ?", ids).Find(&rows).Error; err != nil {
				return err
			}
			for _, r := range rows {
				m := r.toMessage()
				if err := tx.ftsAdd(&m); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("sqlitebase: full-text index: %w", err)
		}
	}
	return b.db.Exec(`INSERT INTO meta (key, value) VALUES ('fts', '1')
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`).Error
}

// DropFTS removes the full-text index and says so in meta, so that editors
// stop using it. The tosser calls it when the index is turned off: left in
// place, it would go stale.
func (b *Base) DropFTS() error {
	return b.write(func(tx *Base) error {
		for _, stmt := range []string{
			`DELETE FROM meta WHERE key = 'fts'`,
			`DROP TABLE IF EXISTS messages_fts`,
			`DROP TABLE IF EXISTS x_motoss_fts`,
			`DROP TABLE IF EXISTS x_motoss_fts_meta`,
		} {
			if err := tx.db.Exec(stmt).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// RebuildFTS builds the full-text index again from the messages, for a
// base opened with Options.FTS.
func (b *Base) RebuildFTS() error {
	if b.fts == nil {
		return fmt.Errorf("sqlitebase: the full-text index is not kept by this program")
	}
	if err := b.DropFTS(); err != nil {
		return err
	}
	return b.ensureFTS()
}

// FTSPresent reports whether any part of a full-text index is in the base,
// complete or not.
func (b *Base) FTSPresent() bool {
	var n int64
	b.db.Raw(`SELECT count(*) FROM sqlite_master WHERE name IN ('messages_fts', 'x_motoss_fts')`).Scan(&n)
	return n > 0 || b.HasFTS()
}

// HasFTS reports whether the base has a complete full-text index.
func (b *Base) HasFTS() bool {
	v, _ := b.Meta("fts")
	return v == "1"
}

func (b *Base) areaCharset(areaID int64) (string, error) {
	var cs *string
	err := b.db.Raw(`SELECT default_charset FROM areas WHERE id = ?`, areaID).Scan(&cs).Error
	if cs == nil {
		return "", err
	}
	return *cs, err
}

// ftsAdd indexes a message that is not yet in the index. Messages waiting
// for export are left out: they are indexed when exported.
func (b *Base) ftsAdd(m *msgbase.Message) error {
	if b.fts == nil || m.State == msgbase.LocalNew {
		return nil
	}
	var n int64
	if err := b.db.Raw(`SELECT count(*) FROM x_motoss_fts WHERE id = ?`, m.ID).Scan(&n).Error; err != nil || n > 0 {
		return err
	}
	cs, err := b.areaCharset(m.AreaID)
	if err != nil {
		return err
	}
	subject, from, to, body := b.fts.text(m, cs)
	if err := b.db.Exec(`INSERT INTO messages_fts (rowid, subject, from_name, to_name, body) VALUES (?, ?, ?, ?, ?)`,
		m.ID, subject, from, to, body).Error; err != nil {
		return err
	}
	return b.db.Exec(`INSERT INTO x_motoss_fts (id, area_charset) VALUES (?, ?)`, m.ID, cs).Error
}

// ftsRemove takes a message out of the index, with the very text it was
// indexed with. Messages not in the index are left alone.
func (b *Base) ftsRemove(id int64) error {
	if b.fts == nil {
		return nil
	}
	var cs []string
	if err := b.db.Raw(`SELECT area_charset FROM x_motoss_fts WHERE id = ?`, id).Scan(&cs).Error; err != nil || len(cs) == 0 {
		return err
	}
	var r messageRow
	if err := b.db.First(&r, id).Error; err != nil {
		return notFound(err)
	}
	m := r.toMessage()
	subject, from, to, body := b.fts.text(&m, cs[0])
	if err := b.db.Exec(`INSERT INTO messages_fts (messages_fts, rowid, subject, from_name, to_name, body)
		VALUES ('delete', ?, ?, ?, ?, ?)`, id, subject, from, to, body).Error; err != nil {
		return err
	}
	return b.db.Exec(`DELETE FROM x_motoss_fts WHERE id = ?`, id).Error
}

// ftsRemoveWhere takes out every indexed message the condition selects.
func (b *Base) ftsRemoveWhere(cond string, args ...any) error {
	if b.fts == nil {
		return nil
	}
	var ids []int64
	if err := b.db.Raw(`SELECT id FROM messages WHERE `+cond, args...).Scan(&ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if err := b.ftsRemove(id); err != nil {
			return err
		}
	}
	return nil
}
