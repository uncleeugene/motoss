package squish

import (
	"testing"
	"time"
)

func TestDOSStamp(t *testing.T) {
	// 2024-05-28 23:41:18
	got := stamp(uint16(28|5<<5|44<<9), uint16(9|41<<5|23<<11))
	if want := time.Date(2024, 5, 28, 23, 41, 18, 0, time.Local); !got.Equal(want) {
		t.Errorf("stamp %v, want %v", got, want)
	}
	if !stamp(0, 0).IsZero() || !stamp(uint16(0|1<<5), 0).IsZero() {
		t.Error("invalid stamps are not zero")
	}
}
