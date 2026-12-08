package term

import "testing"

func TestInputEnvironmentRequiresOwnedTokenAndValidatedFields(t *testing.T) {
	for _, test := range []struct {
		name, report string
		want         int
	}{
		{"valid", "octays-input;owner;other;C.UTF-8", 1},
		{"utf8", "octays-input;owner;utf8;", 1},
		{"unknown", "octays-input;owner;unknown;", 1},
		{"foreign", "octays-input;other;other;C.UTF-8", 0},
		{"missing-token", "octays-input;;other;C.UTF-8", 0},
		{"invalid-charset", "octays-input;owner;C;C.UTF-8", 0},
		{"unsafe-locale", "octays-input;owner;other;C.UTF-8$(id)", 0},
		{"extra-field", "octays-input;owner;other;C.UTF-8;extra", 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			screen := New(80, 24, 0)
			screen.SetPromptToken("owner")
			calls := 0
			screen.SetInputEnvironment(func(environment InputEnvironment) {
				calls++
				if test.name == "valid" && (environment.Charset != "other" || environment.Locale != "C.UTF-8") {
					t.Fatalf("wrong environment: %+v", environment)
				}
			})
			for _, b := range []byte("\x1b]777;" + test.report + "\x07") {
				screen.Write([]byte{b})
			}
			if calls != test.want || screen.RowText(0) != "" {
				t.Fatalf("calls=%d want=%d; report leaked to screen %q", calls, test.want, screen.RowText(0))
			}
		})
	}
	screen := New(80, 24, 0)
	screen.SetInputEnvironment(func(InputEnvironment) { t.Fatal("unowned terminal trusted environment") })
	screen.Write([]byte("\x1b]777;octays-input;;other;C.UTF-8\x07"))
}
