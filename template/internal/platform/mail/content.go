package mail

import (
	_ "embed"
	"html/template"
	"strings"

	"example.com/app/internal/settings"
)

// Part is one piece of a mail, such as a paragraph or a button. New puts them together.
type Part struct {
	kind        string
	text        string
	label, tone string // of a title
	url         string // of a button
	facts       []Fact
}

// Fact is a name with its value, such as Email and ana@example.com.
type Fact struct{ Name, Value string }

// Title is a heading. Most mails start with one.
func Title(text string) Part { return Part{kind: "title", text: text} }

// Bad is a heading below a red label, such as Down.
func Bad(label, text string) Part { return Part{kind: "title", text: text, label: label, tone: "bad"} }

// Good is a heading below a green label, such as Back up.
func Good(label, text string) Part {
	return Part{kind: "title", text: text, label: label, tone: "good"}
}

// Text is a paragraph. A line break in it stays one.
func Text(text string) Part { return Part{kind: "text", text: text} }

// Note is a paragraph in small print, such as what to do if the mail was not expected.
func Note(text string) Part { return Part{kind: "note", text: text} }

// Code is something to copy, large and alone on its line.
func Code(code string) Part { return Part{kind: "code", text: code} }

// Facts is a table of names and values.
func Facts(facts ...Fact) Part { return Part{kind: "facts", facts: facts} }

// Button is a link that stands out. One in each mail is best. In the plain text, the
// address is on a line of its own.
func Button(text, url string) Part { return Part{kind: "button", text: text, url: url} }

// Line separates what is above from what is below.
func Line() Part { return Part{kind: "line"} }

// Preview is what a list of mails shows after the subject, and the mail itself does not.
// Without one, that is the first paragraph. Never put a code in it: phones show it while
// they are locked.
func Preview(text string) Part { return Part{kind: "preview", text: text} }

// New writes a mail from its parts, once as plain text and once as HTML in the look of the
// app. The parts are plain text: what users typed is safe in them, and HTML has no effect.
//
//	mail.New(user.Email, "Your invoice",
//		mail.Title("Your invoice is ready"),
//		mail.Text("Please pay it by Friday."),
//		mail.Button("See the invoice", baseURL+"/invoices/"+id))
func New(to, subject string, parts ...Part) Message {
	return Message{To: to, Subject: subject, Text: plain(parts), HTML: styled(subject, parts)}
}

func plain(parts []Part) string {
	var blocks []string
	for _, p := range parts {
		block := strings.TrimSpace(p.text)
		switch p.kind {
		case "preview":
			continue
		case "title":
			if p.label != "" {
				block = strings.ToUpper(p.label) + "  " + block
			}
		case "facts":
			lines := make([]string, len(p.facts))
			for i, f := range p.facts {
				lines[i] = f.Name + ": " + f.Value
			}
			block = strings.Join(lines, "\n")
		case "button":
			block += ":\n" + p.url
		case "line":
			block = "----------"
		}
		blocks = append(blocks, block)
	}
	return strings.Join(blocks, "\n\n") + "\n"
}

//go:embed template.html
var source string

var page = template.Must(template.New("mail").Parse(source))

// look is the colours of one theme, which are those of web/src/styles.css: mail programs
// know no variables, so they are here once more. A test compares the two.
type look struct {
	Page, Card, Line, Ink, Ink2        string
	Accent, OnAccent                   string
	BadInk, BadSoft, GoodInk, GoodSoft string
}

var (
	light = look{
		Page: "#f6f8f9", Card: "#ffffff", Line: "#dde3e6", Ink: "#0c1215", Ink2: "#56636b",
		Accent: "#117474", OnAccent: "#ffffff",
		BadInk: "#b3261e", BadSoft: "#fdeceb", GoodInk: "#17703a", GoodSoft: "#e4f5ea",
	}
	dark = look{
		Page: "#0f1416", Card: "#151b1e", Line: "#232c31", Ink: "#edf2f4", Ink2: "#9ba8af",
		Accent: "#38f2f2", OnAccent: "#052a2a",
		BadInk: "#ff8b82", BadSoft: "#3a1513", GoodInk: "#5dd596", GoodSoft: "#0f2d1d",
	}
)

// Outlook on Windows ignores max-width, so it gets a table of a fixed width around the
// mail. The template would remove these comments if they were in it.
const (
	outlookStart = `<!--[if mso]><table role="presentation" width="560" cellpadding="0" cellspacing="0" border="0"><tr><td><![endif]-->`
	outlookEnd   = `<!--[if mso]></td></tr></table><![endif]-->`
)

// previewEnd is empty space, so that a list of mails does not go on with the text below.
var previewEnd = strings.Repeat("\u034f\u200c\u00a0", 80)

type htmlPart struct {
	Kind, Text, Label, Tone, URL string
	Lines                        []string
	Facts                        []Fact
}

func styled(subject string, parts []Part) string {
	data := struct {
		Subject, Preview, PreviewEnd, App, Footer string
		Light, Dark                               look
		Font                                      template.CSS
		OutlookStart, OutlookEnd                  template.HTML
		Parts                                     []htmlPart
	}{
		Subject: oneLine(subject), App: settings.AppName,
		Footer: "This is an automatic mail from " + settings.AppName + ".",
		Light:  light, Dark: dark,
		Font:       "-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif",
		PreviewEnd: previewEnd, OutlookStart: outlookStart, OutlookEnd: outlookEnd,
	}
	for _, p := range parts {
		switch {
		case p.kind == "preview":
			data.Preview = oneLine(p.text)
			continue
		case p.kind == "text" && data.Preview == "":
			data.Preview = oneLine(p.text)
		}
		text := strings.TrimSpace(p.text)
		data.Parts = append(data.Parts, htmlPart{
			Kind: p.kind, Text: text, Label: p.label, Tone: p.tone, URL: p.url,
			Lines: strings.Split(text, "\n"), Facts: p.facts,
		})
	}
	var out strings.Builder
	if err := page.Execute(&out, data); err != nil {
		panic(err) // only a mistake in the template, which the tests find
	}
	return out.String()
}
