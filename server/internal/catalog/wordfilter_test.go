package catalog

import "testing"

func TestWordFilter(t *testing.T) {
	gameCatalog, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	words := gameCatalog.Words

	t.Run("both CP949 tables load", func(t *testing.T) {
		if len(words.curses) != 312 || len(words.nickname) != 3769 {
			t.Fatalf("loaded %d curses and %d nickname bans, want 312 and 3769", len(words.curses), len(words.nickname))
		}
	})

	t.Run("a curse is masked one star per character, ignoring case", func(t *testing.T) {
		if got := words.Mask("go to adultzone now"); got != "go to ********* now" {
			t.Fatalf("masked to %q", got)
		}
	})

	t.Run("a clean line passes untouched", func(t *testing.T) {
		if got := words.Mask("nice shot"); got != "nice shot" {
			t.Fatalf("masked to %q", got)
		}
	})

	t.Run("Korean keywords decode and match", func(t *testing.T) {
		// Curse.csv row 6 is CP949 BEBE B9DF.
		if got := words.Mask("ab씨발cd"); got != "ab**cd" {
			t.Fatalf("masked to %q", got)
		}
	})

	t.Run("names with a banned keyword are refused", func(t *testing.T) {
		if words.NicknameAllowed("TheAbuseKing") {
			t.Fatal("ABUSE is in Nickname.csv")
		}
		if !words.NicknameAllowed("Ranger42") {
			t.Fatal("an ordinary name was refused")
		}
	})
}
