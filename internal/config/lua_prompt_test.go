package config

import "testing"

func TestPromptSpecs(t *testing.T) {
	setTestDataDir(t)
	rt := openKeybindRuntime(t, t.TempDir(), OpenOptions{NoConfig: true})
	host := &stubHost{}
	rt.AttachHost(host)
	if _, err := rt.Eval(`onon.prompt({ label = "Page", text = 4, lines = true, secret = true }, function(text) answer = text end)`); err != nil {
		t.Fatal(err)
	}
	p := host.prompt
	if p.Label != "Page" || p.Text != "4" || !p.Lines || !p.Secret || p.Generation != rt.Generation() {
		t.Fatalf("asked %+v", p)
	}
	for _, code := range []string{
		`onon.prompt({}, print)`, `onon.prompt({ label = {} }, print)`, `onon.prompt({ label = "Page" })`, `onon.prompt("Page", print)`,
	} {
		if _, err := rt.Eval(code); err == nil {
			t.Errorf("%s was taken", code)
		}
	}
	if err := rt.Reload(); err != nil {
		t.Fatal(err)
	}
	if err := p.Answer("5", true); err != nil {
		t.Fatalf("an answer to Lua since reloaded: %v", err)
	}
}
