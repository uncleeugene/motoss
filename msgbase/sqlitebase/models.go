package sqlitebase

import (
	"time"

	"github.com/uncleeugene/motoss/msgbase"
)

// Rows mirror the spec's tables column for column. Times are INTEGER Unix
// seconds and optional columns are pointers (NULL when absent), as the
// spec stores them; the public msgbase types use time.Time and "".

type metaRow struct {
	Key   string `gorm:"column:key;primaryKey"`
	Value string `gorm:"column:value"`
}

func (metaRow) TableName() string { return "meta" }

type areaRow struct {
	ID             int64   `gorm:"column:id;primaryKey"`
	Tag            string  `gorm:"column:tag"`
	Kind           string  `gorm:"column:kind"`
	Description    *string `gorm:"column:description"`
	DefaultCharset *string `gorm:"column:default_charset"`
	Aka            *string `gorm:"column:aka"`
	Grp            *string `gorm:"column:grp"`
	ReadOnly       bool    `gorm:"column:read_only"`
	CreatedAt      int64   `gorm:"column:created_at;autoCreateTime:false"`
}

func (areaRow) TableName() string { return "areas" }

type messageRow struct {
	ID         int64   `gorm:"column:id;primaryKey"`
	AreaID     int64   `gorm:"column:area_id"`
	FromName   []byte  `gorm:"column:from_name"`
	ToName     []byte  `gorm:"column:to_name"`
	Subject    []byte  `gorm:"column:subject"`
	OrigAddr   *string `gorm:"column:orig_addr"`
	DestAddr   *string `gorm:"column:dest_addr"`
	DateRaw    []byte  `gorm:"column:date_raw"`
	WrittenAt  *int64  `gorm:"column:written_at"`
	TZOffset   *int    `gorm:"column:tz_offset"`
	ArrivedAt  int64   `gorm:"column:arrived_at"`
	Attr       int64   `gorm:"column:attr"`
	Cost       int64   `gorm:"column:cost"`
	Text       []byte  `gorm:"column:text"`
	Charset    *string `gorm:"column:charset"`
	MsgID      *string `gorm:"column:msgid"`
	Reply      *string `gorm:"column:reply"`
	ReplyToID  *int64  `gorm:"column:reply_to_id"`
	State      string  `gorm:"column:state"`
	ExportedAt *int64  `gorm:"column:exported_at"`
	FromLink   *string `gorm:"column:from_link"`
	OrigArea   *string `gorm:"column:orig_area"`
	Reason     *string `gorm:"column:reason"`
	CopyOfID   *int64  `gorm:"column:copy_of_id"`
}

func (messageRow) TableName() string { return "messages" }

type lastreadRow struct {
	Reader string `gorm:"column:reader;primaryKey"`
	AreaID int64  `gorm:"column:area_id;primaryKey"`
	LastID int64  `gorm:"column:last_id"`
	HighID int64  `gorm:"column:high_id"`
}

func (lastreadRow) TableName() string { return "lastread" }

type flagRow struct {
	Reader    string `gorm:"column:reader;primaryKey"`
	MessageID int64  `gorm:"column:message_id;primaryKey"`
	Flags     int64  `gorm:"column:flags"`
	ReadAt    *int64 `gorm:"column:read_at"`
}

func (flagRow) TableName() string { return "message_flags" }

// ---- conversions -----------------------------------------------------------

func opt(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func optID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}

func id(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func optTime(t time.Time) *int64 {
	if t.IsZero() {
		return nil
	}
	u := t.Unix()
	return &u
}

func unixTime(p *int64) time.Time {
	if p == nil {
		return time.Time{}
	}
	return time.Unix(*p, 0).UTC()
}

// nonNil keeps NOT NULL blob columns from receiving NULL for empty values.
func nonNil(b []byte) []byte {
	if b == nil {
		return []byte{}
	}
	return b
}

func areaFrom(a *msgbase.Area) areaRow {
	return areaRow{
		ID: a.ID, Tag: a.Tag, Kind: string(a.Kind),
		Description: opt(a.Description), DefaultCharset: opt(a.DefaultCharset),
		Aka: opt(a.AKA), Grp: opt(a.Group), ReadOnly: a.ReadOnly,
		CreatedAt: a.CreatedAt.Unix(),
	}
}

func (r areaRow) toArea() msgbase.Area {
	return msgbase.Area{
		ID: r.ID, Tag: r.Tag, Kind: msgbase.AreaKind(r.Kind),
		Description: str(r.Description), DefaultCharset: str(r.DefaultCharset),
		AKA: str(r.Aka), Group: str(r.Grp), ReadOnly: r.ReadOnly,
		CreatedAt: time.Unix(r.CreatedAt, 0).UTC(),
	}
}

func messageFrom(m *msgbase.Message) messageRow {
	return messageRow{
		ID: m.ID, AreaID: m.AreaID,
		FromName: nonNil(m.From), ToName: nonNil(m.To), Subject: nonNil(m.Subject),
		OrigAddr: opt(m.OrigAddr), DestAddr: opt(m.DestAddr),
		DateRaw: m.DateRaw, WrittenAt: optTime(m.WrittenAt), TZOffset: m.TZOffset,
		ArrivedAt: m.ArrivedAt.Unix(),
		Attr:      int64(m.Attr), Cost: int64(m.Cost), Text: nonNil(m.Text), Charset: opt(m.Charset),
		MsgID: opt(m.MsgID), Reply: opt(m.Reply), ReplyToID: optID(m.ReplyToID),
		State: string(m.State), ExportedAt: optTime(m.ExportedAt),
		FromLink: opt(m.FromLink), OrigArea: opt(m.OrigArea), Reason: opt(m.Reason),
		CopyOfID: optID(m.CopyOfID),
	}
}

func (r messageRow) toMessage() msgbase.Message {
	return msgbase.Message{
		ID: r.ID, AreaID: r.AreaID,
		From: r.FromName, To: r.ToName, Subject: r.Subject,
		OrigAddr: str(r.OrigAddr), DestAddr: str(r.DestAddr),
		DateRaw: r.DateRaw, WrittenAt: unixTime(r.WrittenAt), TZOffset: r.TZOffset,
		ArrivedAt: time.Unix(r.ArrivedAt, 0).UTC(),
		Attr:      uint16(r.Attr), Cost: uint16(r.Cost), Text: r.Text, Charset: str(r.Charset),
		MsgID: str(r.MsgID), Reply: str(r.Reply), ReplyToID: id(r.ReplyToID),
		State: msgbase.State(r.State), ExportedAt: unixTime(r.ExportedAt),
		FromLink: str(r.FromLink), OrigArea: str(r.OrigArea), Reason: str(r.Reason),
		CopyOfID: id(r.CopyOfID),
	}
}
