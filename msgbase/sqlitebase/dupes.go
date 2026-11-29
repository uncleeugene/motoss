package sqlitebase

import (
	"crypto/sha256"
	"strings"
	"time"

	"github.com/uncleeugene/motoss/msgbase"
)

// The duplicate history is the tosser's private data (spec Section 9), in
// a table of its own in the same file, so it is written in the same
// transaction as the messages. Editors ignore it.
const dupesDDL = `CREATE TABLE IF NOT EXISTS x_motoss_dupes (
    area    TEXT    NOT NULL,
    key     BLOB    NOT NULL,
    id      TEXT    NOT NULL,
    seen_at INTEGER NOT NULL,
    PRIMARY KEY (area, key)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS x_motoss_dupes_age ON x_motoss_dupes(area, seen_at);`

var _ msgbase.DupeStore = (*Base)(nil)

// EnsureDupes creates the duplicate history table if it is missing. The
// tosser calls it once at start; editors never do.
func (b *Base) EnsureDupes() error { return b.db.Exec(dupesDDL).Error }

func dupeKey(area, id string) []byte {
	sum := sha256.Sum256([]byte(strings.ToUpper(area) + "\x00" + id))
	return sum[:16]
}

func (b *Base) SeenDupe(area, id string, at time.Time) (bool, error) {
	area = strings.ToUpper(area)
	res := b.db.Exec(`INSERT INTO x_motoss_dupes (area, key, id, seen_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (area, key) DO NOTHING`, area, dupeKey(area, id), id, at.Unix())
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 1 {
		return false, nil
	}
	// The key exists; it is a duplicate only if the stored ID is the same
	// (a hash collision with another message is not).
	var stored string
	if err := b.db.Raw(`SELECT id FROM x_motoss_dupes WHERE area = ? AND key = ?`, area, dupeKey(area, id)).Scan(&stored).Error; err != nil {
		return false, err
	}
	return stored == id, nil
}

func (b *Base) ExpireDupes(area string, before time.Time) (int, error) {
	res := b.db.Exec(`DELETE FROM x_motoss_dupes WHERE area = ? AND seen_at < ?`, strings.ToUpper(area), before.Unix())
	return int(res.RowsAffected), res.Error
}
