package langpack

import (
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// tdesktopStringReference is the regexp tdesktopStringIndexes replaced; the
// scan must find exactly what it finds.
var tdesktopStringReference = regexp.MustCompile(`(?s)"((?:\\.|[^"\\])*)"\s*=\s*"((?:\\.|[^"\\])*)";`)

func assertSameAsRegexp(t *testing.T, name, text string) {
	t.Helper()
	want := tdesktopStringReference.FindAllStringSubmatchIndex(text, -1)
	got := tdesktopStringIndexes(text)
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: scan = %v, regexp = %v (text %q)", name, got, want, text)
	}
}

func TestTDesktopStringIndexesMatchRegexp(t *testing.T) {
	cases := []string{
		``,
		`"a" = "b";`,
		`"a"="b";"c"	=
"d";`,
		`"a" = "b"`,
		`"a" = "b" ;`,
		`"a" "b" = "c";`,
		`/* "comment" */ "k" = "v";`,
		`// "x" = "y" ; "k" = "v";`,
		`"esc\"aped" = "va\\lue\n";`,
		`"trailing\`,
		`"k" = "v\`,
		`"k" = "unterminated;
"next" = "ok";`,
		"\"k\"\v= \"v\";",
		"\"k\" \f=\r\n\"v\";",
		"\"\xff\\\xe2\" = \"\xe2\x82\xac\\\xe2\x82\xac\";",
		`"" = "";`,
		`""=""; ""=""`,
		`"a" = "b";"`,
		`"x = "y";`,
		`"a" = "b"; "c" = "d" "e" = "f";`,
	}
	for i, text := range cases {
		assertSameAsRegexp(t, "case "+string(rune('a'+i)), text)
	}

	alphabet := []string{`"`, `"`, `\`, `=`, `;`, ` `, "\n", "\t", "\v", "\r", "a", "é", "\xff", "€", `\"`, `" = "`, `";`}
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 50000; i++ {
		var b strings.Builder
		for n := rng.Intn(24); n >= 0; n-- {
			b.WriteString(alphabet[rng.Intn(len(alphabet))])
		}
		assertSameAsRegexp(t, "random", b.String())
	}
}

// The bundled seed is the real input: every file of two platforms must scan
// exactly as the regexp did.
func TestTDesktopStringIndexesMatchRegexpOnBundledSeed(t *testing.T) {
	if testing.Short() {
		t.Skip("reads the bundled langpack seed")
	}
	for _, platform := range []string{"tdesktop", "weba"} {
		files, err := filepath.Glob(filepath.Join("..", "..", "..", "data", "langpack", platform, "*.strings"))
		if err != nil {
			t.Fatal(err)
		}
		if len(files) == 0 {
			t.Skipf("no bundled %s langpack files", platform)
		}
		for _, file := range files {
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			assertSameAsRegexp(t, filepath.Base(file), string(data))
		}
	}
}
