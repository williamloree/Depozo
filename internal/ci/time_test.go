package ci

import (
	"testing"
	"time"
)

func TestCron(t *testing.T) {
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, x := range []struct{ cron, now, want string }{
		{"*/15 * * * *", "2026-12-31 10:07", "2026-12-31 10:15"},
		{"0 3 * * *", "2026-12-31 03:00", "2027-01-01 03:00"},
		{"30 8 1 * *", "2026-12-31 10:00", "2027-01-01 08:30"},
		{"0 9 * * 1-5", "2026-12-31 10:00", "2027-01-01 09:00"},
		{"0 9 * * 7", "2026-12-31 10:00", "2027-01-03 09:00"},
		{"0 0 29 2 *", "2026-12-31 10:00", "2028-02-29 00:00"},
	} {
		c, err := ParseCron(x.cron)
		if err != nil {
			t.Fatal(x.cron, err)
		}
		if got := c.Next(at(x.now)); !got.Equal(at(x.want)) {
			t.Errorf("%s after %s: %s, want %s", x.cron, x.now, got, x.want)
		}
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "*/0 * * * *", "a * * * *", "5-1 * * * *", "0 0 31 2 *", "* * * * * *"} {
		if _, err := ParseCron(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	for _, x := range []struct {
		now, last string
		want      bool
	}{{"2026-12-31 02:00", "2026-12-30 03:01", false}, {"2026-12-31 03:00", "2026-12-30 03:01", true}, {"2026-12-31 14:00", "2026-12-30 20:00", true}, {"2026-12-31 14:00", "2026-12-31 13:00", false}} {
		if Due(at(x.now), 3, at(x.last).Unix()) != x.want {
			t.Error("due", x)
		}
	}
	if Due(at("2026-12-31 14:00"), -1, 0) {
		t.Error("never means never")
	}
}

func TestNextRef(t *testing.T) {
	for _, x := range [][3]string{{"ghcr.io/williamloree/depozo:latest", "v0.4.0", "ghcr.io/williamloree/depozo:latest"}, {"localhost:5000/depozo", "v0.4.0", "localhost:5000/depozo:latest"},
		{"ghcr.io/williamloree/depozo:v0.3.0", "v0.4.0", "ghcr.io/williamloree/depozo:v0.4.0"}, {"x/depozo:v1@sha256:ab", "v2.0.0", "x/depozo:v2.0.0"}} {
		if got := nextRef(x[0], x[1]); got != x[2] {
			t.Error(x, got)
		}
	}
	if got := tooMany(map[string]Save{"a": {}, "c": {}, "b": {}}, 2); len(got) != 1 || got[0] != "a" {
		t.Error(got)
	}
}
