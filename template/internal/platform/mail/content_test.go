package mail

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"example.com/app/internal/settings"
)

func TestNewSaysTheSameTwice(t *testing.T) {
	m := New("ana@example.com", "Hello",
		Preview("Only in the list"), Bad("Down", "Our shop"), Good("Back up", "Our blog"), Title("News"),
		Text("First\nSecond"), Code("ABCD-EFGH"), Facts(Fact{"Name", "Ana"}, Fact{"Email", "ana@example.com"}),
		Line(), Button("See it", "https://app.example.com/a?b=1&c=2"), Note("Small print"))

	const text = `DOWN  Our shop

BACK UP  Our blog

News

First
Second

ABCD-EFGH

Name: Ana
Email: ana@example.com

----------

See it:
https://app.example.com/a?b=1&c=2

Small print
`
	if m.To != "ana@example.com" || m.Subject != "Hello" || m.Text != text {
		t.Errorf("mail to %q, %q:\n%s\nwant:\n%s", m.To, m.Subject, m.Text, text)
	}
	for _, want := range []string{
		"Only in the list", ">Down<", ">Our shop</h1>", ">Back up<", ">News</h1>", "First<br>Second", ">ABCD-EFGH<",
		">Name<", ">Ana<", `href="https://app.example.com/a?b=1&amp;c=2"`, ">See it</a>", ">Small print<",
		"<!--[if mso]>", settings.AppName,
	} {
		if !strings.Contains(m.HTML, want) {
			t.Errorf("the HTML lacks %q", want)
		}
	}
	// The template replaces a value that it finds unsafe with this.
	if strings.Contains(m.HTML, "ZgotmplZ") {
		t.Error("the HTML lacks a colour or a font")
	}
	// Gmail cuts off what is longer than 102 KB.
	if len(m.HTML) > 50_000 {
		t.Errorf("the HTML has %d bytes", len(m.HTML))
	}
}

func TestPreviewIsTheFirstParagraph(t *testing.T) {
	m := New("ana@example.com", "Hello", Title("News"), Text("First\nline"), Text("Second"))
	if !strings.Contains(m.HTML, "overflow:hidden;\">First line\u034f") {
		t.Errorf("the preview is not the first paragraph:\n%s", m.HTML)
	}
}

// Names, for example, are typed by users.
func TestNewKeepsHTMLOut(t *testing.T) {
	const attack = `<img src=x onerror=alert(1)>"</td>`
	m := New("ana@example.com", attack, Preview(attack), Bad(attack, attack), Text(attack), Note(attack), Code(attack),
		Facts(Fact{attack, attack}), Button(attack, "javascript:alert(1)"))
	if strings.Contains(m.HTML, "<img") || strings.Contains(m.HTML, `"</td>`) || strings.Contains(m.HTML, "javascript:") {
		t.Errorf("the HTML has what a user typed:\n%s", m.HTML)
	}
}

func TestLookIsThatOfTheWebApp(t *testing.T) {
	css, err := os.ReadFile("../../../web/src/styles.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, light, dark string }{
		{"panel", light.Page, dark.Page},
		{"raised", light.Card, dark.Card},
		{"line", light.Line, dark.Line},
		{"ink", light.Ink, dark.Ink},
		{"ink-2", light.Ink2, dark.Ink2},
		{"accent", light.Accent, dark.Accent},
		{"on-accent", light.OnAccent, dark.OnAccent},
		{"danger-ink", light.BadInk, dark.BadInk},
		{"danger-soft", light.BadSoft, dark.BadSoft},
		{"success-ink", light.GoodInk, dark.GoodInk},
		{"success-soft", light.GoodSoft, dark.GoodSoft},
	} {
		found := regexp.MustCompile(`--color-` + c.name + `: (light-dark\([^)]*\))`).FindSubmatch(css)
		want := fmt.Sprintf("light-dark(%s, %s)", c.light, c.dark)
		if found == nil || string(found[1]) != want {
			t.Errorf("--color-%s is %q in web/src/styles.css, but %s in content.go: change both together", c.name, found, want)
		}
	}
}
