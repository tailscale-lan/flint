package l10n

import (
	"regexp"
	"slices"
	"testing"
)

func TestRussian(t *testing.T) {
	if got := T("ru", "Connect"); got == "Connect" || got == "" {
		t.Fatalf("Connect has no Russian: %q", got)
	}
	if got := T("en", "Connect"); got != "Connect" {
		t.Fatalf("English is the key: %q", got)
	}
	if got := F("ru", "%d ms", 56); got != "56 мс" {
		t.Fatalf("format: %q", got)
	}
	for n, want := range map[int]string{1: "1 сервер", 3: "3 сервера", 5: "5 серверов", 11: "11 серверов", 21: "21 сервер", 22: "22 сервера"} {
		if got := N("ru", "%d servers", n); got != want {
			t.Errorf("N(%d) = %q, want %q", n, got, want)
		}
	}
	if len(ru) < 150 {
		t.Fatalf("only %d strings read", len(ru))
	}
}

func TestSimplifiedChinese(t *testing.T) {
	if got := T("zh-Hans", "Connect"); got != "连接" {
		t.Fatalf("Connect: %q", got)
	}
	for _, n := range []int{1, 3, 5} {
		if got, want := N("zh-Hans", "%d servers", n), F("zh-Hans", "%d 个服务器", n); got != want {
			t.Errorf("N(%d) = %q, want %q", n, got, want)
		}
	}
	verbs := regexp.MustCompile(`%[@d%]`)
	for key := range ru {
		text, ok := zhHans[key]
		if !ok {
			t.Errorf("no Chinese for %q", key)
		}
		if !slices.Equal(verbs.FindAllString(key, -1), verbs.FindAllString(text, -1)) {
			t.Errorf("%q: the Chinese %q does not take the same arguments", key, text)
		}
	}
	for key := range zhHans {
		if _, ok := ru[key]; !ok {
			t.Errorf("the Chinese for %q has no Russian", key)
		}
	}
	for key := range plurals["ru"] {
		if plurals["zh-Hans"][key]["other"] == "" {
			t.Errorf("no Chinese count for %q", key)
		}
	}
}

func TestLocale(t *testing.T) {
	for name, want := range map[string]string{
		"ru_RU.UTF-8": "ru", "zh_CN.UTF-8": "zh-Hans", "zh_SG": "zh-Hans", "zh": "zh-Hans", "zh-Hans-HK": "zh-Hans",
		"zh_TW.UTF-8": "en", "zh_HK": "en", "zh-Hant": "en", "en_US.UTF-8": "en", "C.UTF-8": "en", "de_DE@euro": "en", "": "en",
	} {
		if got := Locale(name); got != want {
			t.Errorf("Locale(%q) = %q, want %q", name, got, want)
		}
	}
}
