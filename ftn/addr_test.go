package ftn

import "testing"

func TestParseAddr(t *testing.T) {
	cases := []struct {
		in   string
		want Addr
		str  string
	}{
		{"2:5083/85", Addr{2, 5083, 85, 0, ""}, "2:5083/85"},
		{"2:5083/85.1", Addr{2, 5083, 85, 1, ""}, "2:5083/85.1"},
		{"2:5083/85.0", Addr{2, 5083, 85, 0, ""}, "2:5083/85"},
		{"2:5083/85.100@fidonet", Addr{2, 5083, 85, 100, "fidonet"}, "2:5083/85.100"},
		{"65535:65535/65535.65535", Addr{65535, 65535, 65535, 65535, ""}, "65535:65535/65535.65535"},
	}
	for _, c := range cases {
		got, err := ParseAddr(c.in)
		if err != nil || got != c.want || got.String() != c.str {
			t.Errorf("ParseAddr(%q) = %+v %q, %v; want %+v %q", c.in, got, got.String(), err, c.want, c.str)
		}
	}
	if got, _ := ParseAddr("2:5083/85.100@fidonet"); got.String5D() != "2:5083/85.100@fidonet" {
		t.Errorf("String5D = %q", got.String5D())
	}
	for _, bad := range []string{"", "5083/85", "2:5083", "2:5083/x", "2:5083/85.", "2:65536/1", "2:5083/85@", "2:-1/1"} {
		if _, err := ParseAddr(bad); err == nil {
			t.Errorf("ParseAddr(%q) succeeded", bad)
		}
	}
}
