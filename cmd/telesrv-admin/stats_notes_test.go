package main

import (
	"strings"
	"testing"
	"time"
)

func TestValidateStatsNote(t *testing.T) {
	now := time.Date(2026, 12, 12, 23, 30, 0, 0, time.UTC)
	ok := []struct {
		day, text, wantDay, wantText string
	}{
		{"2026-12-12", "User count corrected after abuse cleanup", "2026-12-12", "User count corrected after abuse cleanup"},
		{" 2026-12-01 ", "  two\nlines\r\nand\ta tab  ", "2026-12-01", "two lines and a tab"},
		{"2026-12-11", strings.Repeat("я", maxStatsNoteRunes), "2026-12-11", strings.Repeat("я", maxStatsNoteRunes)},
	}
	for _, c := range ok {
		day, text, err := validateStatsNote(c.day, c.text, now)
		if err != nil {
			t.Errorf("validateStatsNote(%q, %q): %v", c.day, c.text, err)
			continue
		}
		if day.Format(statsNoteDayLayout) != c.wantDay || text != c.wantText {
			t.Errorf("validateStatsNote(%q, %q) = %s %q, want %s %q", c.day, c.text, day.Format(statsNoteDayLayout), text, c.wantDay, c.wantText)
		}
	}
	bad := []struct{ day, text string }{
		{"2026-12-13", "tomorrow (UTC) is refused"},
		{"12/12/2026", "wrong format"},
		{"", "no day"},
		{"2019-12-31", "too far back"},
		{"2026-12-12", ""},
		{"2026-12-12", " \n\t "},
		{"2026-12-12", strings.Repeat("a", maxStatsNoteRunes+1)},
		{"2026-12-12", "bell\x07"},
		{"2026-12-12", "bad \xff utf8"},
	}
	for _, c := range bad {
		if _, _, err := validateStatsNote(c.day, c.text, now); err == nil {
			t.Errorf("validateStatsNote(%q, %q) accepted", c.day, c.text)
		}
	}
}

func TestDashboardManageIsAssignable(t *testing.T) {
	for _, p := range assignablePermissions() {
		if p == permissionDashboardManage {
			return
		}
	}
	t.Fatal("dashboard.manage is not assignable, so no named operator could add day notes")
}
