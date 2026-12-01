// Package msgbase defines the message base the tosser and editors share:
// areas, messages, per-reader read state and the hand-over of locally
// written messages to the tosser. It follows docs/msgbase-spec.md.
//
// Base is an interface so that other storage formats can be added later;
// msgbase/sqlitebase implements it on SQLite.
package msgbase

import (
	"errors"
	"time"
)

// AreaKind is the kind of a message area.
type AreaKind string

const (
	Netmail AreaKind = "netmail"
	Echo    AreaKind = "echo"
	Local   AreaKind = "local"
	Bad     AreaKind = "bad"
	Dupe    AreaKind = "dupe"
)

// Area is a message area.
type Area struct {
	ID          int64
	Tag         string
	Kind        AreaKind
	Description string
	// DefaultCharset is used for messages without a CHRS kludge; "" leaves
	// it to the reader.
	DefaultCharset string
	// AKA is the address this system uses in the area; "" means the
	// system address.
	AKA       string
	Group     string
	ReadOnly  bool
	CreatedAt time.Time
}

// State is where a message is in the hand-over to the tosser.
type State string

const (
	// Received messages came from the network.
	Received State = "received"
	// LocalNew messages were written on this system and wait for export.
	LocalNew State = "local"
	// Exported messages were written here and have been sent.
	Exported State = "exported"
)

// Message is a stored message. Byte fields hold the bytes as received, in
// the message's own character set (see the spec, Section 2).
type Message struct {
	ID     int64
	AreaID int64

	From, To, Subject  []byte
	OrigAddr, DestAddr string

	// DateRaw is the FTS-0001 date string as received; nil for local
	// messages.
	DateRaw []byte
	// WrittenAt is when the message was written, in UTC; zero if unknown.
	WrittenAt time.Time
	// TZOffset is the TZUTC offset in minutes east of UTC, if known.
	TZOffset  *int
	ArrivedAt time.Time

	Attr uint16
	Cost uint16
	// Text is the message text without the echomail AREA line.
	Text    []byte
	Charset string

	MsgID, Reply string
	ReplyToID    int64 // 0 when not known

	State      State
	ExportedAt time.Time // zero until exported

	FromLink string
	OrigArea string
	Reason   string
	CopyOfID int64 // 0 when not a copy
}

// Summary is what a message list shows.
type Summary struct {
	ID                int64
	From, To, Subject []byte
	WrittenAt         time.Time
	Charset           string
	Attr              uint16
}

// Message flags, per reader (spec Section 5.5).
const (
	FlagRead   uint32 = 0x01
	FlagMarked uint32 = 0x02
)

// LastRead is a reader's position in an area: the message last read and
// the highest one read. 0 means none.
type LastRead struct{ LastID, HighID int64 }

// PurgeRule says which messages of an area to remove: those that arrived
// before Before, but never the newest Keep messages. Zero values disable
// the respective part.
type PurgeRule struct {
	Before time.Time
	Keep   int
	// MaxCount removes the oldest messages beyond this many; 0 disables.
	MaxCount int
}

// Base is a message base.
type Base interface {
	// Update runs fn in one write transaction: everything fn does is
	// stored together or not at all. The Base passed to fn is only valid
	// inside it.
	Update(fn func(b Base) error) error

	Areas() ([]Area, error)
	// Area looks an area up by tag, case-insensitively.
	Area(tag string) (Area, error)
	CreateArea(a *Area) error
	UpdateArea(a *Area) error
	DeleteArea(id int64) error

	// Add stores a message and sets its ID. It links the thread both ways:
	// the message to the one it replies to, and earlier replies waiting
	// for it.
	Add(m *Message) error
	Get(id int64) (*Message, error)
	// IDs returns the message IDs of an area in order; positions in an
	// editor are indexes into this list.
	IDs(areaID int64) ([]int64, error)
	List(areaID int64, offset, limit int) ([]Summary, error)
	Count(areaID int64) (int, error)
	// Replies returns the IDs of the messages that reply to id.
	Replies(id int64) ([]int64, error)
	Delete(id int64) error
	SetAttr(id int64, attr uint16) error
	// UpdateLocal changes a message that has not been exported yet.
	UpdateLocal(m *Message) error

	// ForRescan returns messages of an area to send to a link again, oldest
	// first: the newest count of them, or those that arrived since since
	// (count 0 and zero since: all). Local messages not yet exported are
	// left out: the export sends them anyway.
	ForRescan(areaID int64, count int, since time.Time) ([]Message, error)

	// Pending returns the messages waiting for export, oldest first.
	Pending() ([]Message, error)
	MarkExported(ids []int64, at time.Time) error

	Flags(reader string, id int64) (uint32, error)
	// SetFlags sets and clears flag bits, keeping the others.
	SetFlags(reader string, id int64, set, clear uint32) error
	Unread(reader string, areaID int64) (int, error)
	// MarkAreaRead sets the read flag on every message of the area and
	// moves the reader's last-read position to the newest one.
	MarkAreaRead(reader string, areaID int64) error
	LastRead(reader string, areaID int64) (LastRead, error)
	// SetLastRead records that the reader is at message id: it becomes
	// LastID, and HighID if higher. It does not set the read flag.
	SetLastRead(reader string, areaID, id int64) error

	// Purge removes old messages of an area by the rule and returns how
	// many it removed.
	Purge(areaID int64, rule PurgeRule) (int, error)

	Close() error
}

// IndexText gives the text of a message for the full-text index (spec
// Section 5.6): subject, names and body decoded to UTF-8, the body without
// kludge, SEEN-BY and PATH lines. areaCharset is the area's default
// character set, for messages that do not name theirs.
type IndexText func(m *Message, areaCharset string) (subject, from, to, body string)

var (
	ErrNotFound = errors.New("msgbase: not found")
	// ErrNotLocal is returned when changing a message that was received or
	// already exported.
	ErrNotLocal = errors.New("msgbase: message is not waiting for export")
)
