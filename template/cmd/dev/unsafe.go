package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
)

// During a deploy the migrations run first, and the old version of the app goes on with
// the new tables until the new one has taken over. This file finds migrations with which
// it would fail. It reads the SQL only roughly: what a function does, or SQL that is put
// together while it runs, it does not know.

const unsafeFix = "make the change in two deploys, see https://github.com/zf201/nullstack/blob/main/docs/add-a-field.md#remove-or-change-a-field" +
	"; if no version that still runs can fail, say why in a line of its own above: -- safe: <why>"

// safeMigrations is the step of null check. It reads every migration, because it cannot
// know which of them the servers have. A comment that is added to an old one is no edit.
func safeMigrations(_ context.Context, w io.Writer) error {
	const dir = "db/migrations"
	found, err := unsafeMigrations(os.DirFS(dir))
	if err != nil {
		return err
	}
	for _, u := range found {
		fmt.Fprintf(w, "%s/%s\n", dir, u)
	}
	if len(found) > 0 {
		return fixable{errors.New("the version of the app that still runs during a deploy can fail with this"), unsafeFix}
	}
	return nil
}

// unsafeChange is one that the old version may not survive.
type unsafeChange struct {
	file string
	line int
	text string
}

func (u unsafeChange) String() string { return fmt.Sprintf("%s:%d: %s", u.file, u.line, u.text) }

func unsafeMigrations(fsys fs.FS) (found []unsafeChange, err error) {
	names, err := fs.Glob(fsys, "*.sql")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		content, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, err
		}
		m := migrationReader{file: name, made: map[string]bool{}, columns: map[string]bool{}}
		m.read(upPart(readSQL(string(content), 1)), false)
		found = append(found, m.found...)
	}
	return found, nil
}

// migrationReader goes through the statements of one file in their order.
type migrationReader struct {
	file  string
	made  map[string]bool // what this file has made so far, which no old version uses
	found []unsafeChange
	// columns are those that the file adds to a table, as table.column, and whether they
	// have a default by now.
	columns map[string]bool
}

func (m *migrationReader) add(line int, text string) {
	m.found = append(m.found, unsafeChange{m.file, line, text})
}

// read looks at each statement. inBlock is for the code in a DO, where a statement also
// starts after some words of the language.
func (m *migrationReader) read(tokens []sqlToken, inBlock bool) {
	start := 0
	for i, t := range tokens {
		opens := inBlock && t.kind == sqlWord && slices.Contains([]string{"begin", "then", "else", "loop"}, t.text)
		if t.is(";") || opens {
			m.statement(tokens[start:i], inBlock)
			start = i + 1
		}
	}
	m.statement(tokens[start:], inBlock)
}

func (m *migrationReader) statement(tokens []sqlToken, inBlock bool) {
	first := slices.IndexFunc(tokens, func(t sqlToken) bool { return t.kind != sqlComment })
	if first < 0 || slices.ContainsFunc(tokens[:first], sqlToken.saysSafe) {
		if first >= 0 {
			m.remember(withoutComments(tokens))
		}
		return
	}
	s := sqlStatement{tokens: tokens[first:]}
	line := s.tokens[0].line
	switch {
	case s.take("create"):
		m.remember(withoutComments(tokens))
	case s.take("drop"):
		m.drop(s, line)
	case s.take("alter"):
		m.alter(s)
	case s.take("do"):
		if s.take("language") {
			s.next()
		}
		for _, t := range s.tokens {
			if t.kind == sqlDollar {
				m.read(readSQL(t.text, t.line), true)
			} else if t.kind == sqlString {
				m.add(line, "DO with its code in single quotes cannot be checked: put it between $$ and $$")
			}
		}
	case inBlock && s.take("execute"):
		m.add(line, "EXECUTE runs SQL that this check cannot read")
	}
}

// remember notes what a statement makes, also one that is said to be safe.
func (m *migrationReader) remember(tokens []sqlToken) {
	s := sqlStatement{tokens: tokens}
	if !s.take("create") {
		return
	}
	s.take("or", "replace")
	for s.takeAny("global", "local", "temp", "temporary", "unlogged", "unique", "recursive", "materialized", "foreign", "constraint", "trusted", "procedural") {
	}
	if s.kind() == "" {
		return
	}
	s.take("concurrently")
	if s.take("if", "not", "exists") {
		return // it may be an old one
	}
	if name := s.name(); name != "" {
		m.made[name] = true
	}
}

// drop is DROP TABLE a, b and so on.
func (m *migrationReader) drop(s sqlStatement, line int) {
	kind := s.kind()
	if kind == "" {
		kind = strings.ToUpper(s.next().text)
		m.add(line, "DROP "+kind+": the old version may still use it")
		return
	}
	s.take("concurrently")
	s.take("if", "exists")
	for {
		name := s.name()
		s.brackets() // the parameters of a function
		of := ""
		if s.take("on") { // a trigger, a policy or a rule of a table
			of = s.name()
		}
		if !m.made[name] && !m.made[of] {
			m.add(line, "DROP "+kind+" "+name+": the old version may still use it")
		}
		delete(m.made, name)
		if !s.take(",") {
			return
		}
	}
}

func (m *migrationReader) alter(s sqlStatement) {
	kind := s.kind()
	if kind == "" {
		return // such as ALTER DEFAULT PRIVILEGES
	}
	s.take("if", "exists")
	s.take("only")
	table := s.name()
	s.brackets()
	of := ""
	if s.take("on") {
		of = s.name()
	}
	s.take("*")
	isNew := m.made[table] || m.made[of]
	for _, action := range s.actions() {
		safe := slices.ContainsFunc(action, sqlToken.saysSafe)
		a := sqlStatement{tokens: withoutComments(action)}
		if len(a.tokens) == 0 {
			continue
		}
		line := a.tokens[0].line
		text := m.action(kind, table, a, isNew)
		if text != "" && !safe && !isNew {
			m.add(line, text)
		}
	}
}

// action says why one part of an ALTER is unsafe, or nothing.
func (m *migrationReader) action(kind, table string, a sqlStatement, isNew bool) string {
	switch {
	case a.take("drop"):
		return "DROP " + a.rest() + " of " + table + ": the old version may still use it"
	case a.take("rename"):
		whole := !slices.ContainsFunc([]string{"column", "constraint", "attribute", "value"}, a.starts)
		if renamed := a; whole && renamed.take("to") && isNew {
			m.made[renamed.name()] = true
		}
		return "RENAME " + a.rest() + " of " + table + ": the old version still uses the old name"
	case a.take("set", "schema"):
		return "SET SCHEMA of " + table + ": the old version still looks for it in the old one"
	case a.take("set", "not", "null"): // of a domain
		return "SET NOT NULL of " + table + ": the old version may still leave it empty"
	case a.take("alter"):
		if !a.take("column") {
			a.take("attribute")
		}
		return m.alterColumn(table, a)
	case a.take("add"):
		return m.addColumn(kind, table, a)
	}
	return ""
}

func (m *migrationReader) alterColumn(table string, a sqlStatement) string {
	name := a.name()
	added, column := false, table+"."+name
	if _, ok := m.columns[column]; ok {
		added = true // the old version does not know it, so it only needs a default
	}
	switch {
	case a.take("type"), a.take("set", "data", "type"):
		if added {
			return ""
		}
		return "the type of " + column + " changes: the old version still expects the old one"
	case a.take("set", "default"):
		if added {
			m.columns[column] = !a.starts("null")
		}
	case a.take("set", "not", "null"):
		if m.columns[column] {
			return ""
		}
		return "SET NOT NULL of " + column + ": the old version may still leave it empty"
	case a.take("drop"):
		if added && !a.starts("default") {
			return ""
		}
		return "DROP " + a.rest() + " of " + column + ": the old version may rely on it"
	}
	return ""
}

// notColumns are what else ADD can be followed by.
var notColumns = []string{"constraint", "primary", "unique", "check", "foreign", "exclude", "value", "table", "generated"}

func (m *migrationReader) addColumn(kind, table string, a sqlStatement) string {
	named := a.take("column") || a.take("attribute")
	if !named {
		if constraint := a; constraint.take("constraint") {
			constraint.name()
			a = constraint
		}
		if a.take("not", "null") {
			return "NOT NULL for " + table + "." + a.name() + ": the old version may still leave it empty"
		}
		if kind != "TABLE" || slices.ContainsFunc(notColumns, a.starts) {
			return ""
		}
	}
	a.take("if", "not", "exists")
	name := a.name()
	var required, filled bool
	if typed := a.next(); typed.kind == sqlWord && strings.Contains(typed.text, "serial") {
		filled = true
	}
	for len(a.tokens) > 0 {
		switch {
		case a.brackets():
		case a.take("is"): // only in an expression
			a.next()
			a.take("null")
		case a.take("not", "null"), a.take("primary", "key"):
			required = true
		case a.take("default"):
			filled = !a.starts("null")
		case a.take("generated"):
			filled = true
		default:
			a.next()
		}
	}
	m.columns[table+"."+name] = filled
	if required && !filled {
		return "the new column " + table + "." + name + " is NOT NULL and has no DEFAULT: the old version does not fill it in, and rows that are there cannot have it"
	}
	return ""
}

// sqlStatement is read from its start.
type sqlStatement struct{ tokens []sqlToken }

func (s *sqlStatement) skipComments() {
	for len(s.tokens) > 0 && s.tokens[0].kind == sqlComment {
		s.tokens = s.tokens[1:]
	}
}

func (s *sqlStatement) next() (t sqlToken) {
	s.skipComments()
	if len(s.tokens) > 0 {
		t, s.tokens = s.tokens[0], s.tokens[1:]
	}
	return t
}

func (s *sqlStatement) starts(word string) bool {
	peek := *s
	return peek.take(word)
}

// take passes over these words, if all of them are next.
func (s *sqlStatement) take(words ...string) bool {
	ahead := *s
	for _, word := range words {
		if !ahead.next().is(word) {
			return false
		}
	}
	*s = ahead
	return true
}

func (s *sqlStatement) takeAny(words ...string) bool {
	return slices.ContainsFunc(words, func(word string) bool { return s.take(word) })
}

// kinds are what CREATE, ALTER and DROP work on. The longer names come first.
var kinds = [][]string{
	{"materialized", "view"}, {"foreign", "table"}, {"event", "trigger"}, {"text", "search", "configuration"}, {"operator", "class"}, {"operator", "family"},
	{"table"}, {"view"}, {"index"}, {"sequence"}, {"type"}, {"domain"}, {"function"}, {"procedure"}, {"routine"}, {"aggregate"},
	{"trigger"}, {"policy"}, {"rule"}, {"schema"}, {"extension"}, {"collation"}, {"statistics"}, {"publication"}, {"role"}, {"user"}, {"database"},
}

// kind takes the kind of thing, and returns it in capitals.
func (s *sqlStatement) kind() string {
	for _, words := range kinds {
		if s.take(words...) {
			return strings.ToUpper(strings.Join(words, " "))
		}
	}
	return ""
}

// name takes a name, maybe with its schema. The schema public is the usual one.
func (s *sqlStatement) name() string {
	name := s.next().text
	for s.take(".") {
		name += "." + s.next().text
	}
	return strings.TrimPrefix(name, "public.")
}

// brackets takes everything up to the bracket that closes the one that is next.
func (s *sqlStatement) brackets() bool {
	if !s.starts("(") {
		return false
	}
	for depth := 0; len(s.tokens) > 0; {
		if t := s.next(); t.is("(") {
			depth++
		} else if t.is(")") {
			if depth--; depth == 0 {
				break
			}
		}
	}
	return true
}

// actions are the parts of an ALTER, which commas separate, each with its comments.
func (s *sqlStatement) actions() (all [][]sqlToken) {
	depth, start := 0, 0
	for i, t := range s.tokens {
		switch {
		case t.is("("):
			depth++
		case t.is(")"):
			depth--
		case t.is(",") && depth == 0:
			all = append(all, s.tokens[start:i])
			start = i + 1
		}
	}
	return append(all, s.tokens[start:])
}

// rest is what is left, for a message.
func (s *sqlStatement) rest() string {
	var words []string
	for _, t := range s.tokens {
		word := t.text
		if t.kind == sqlWord && slices.Contains([]string{"column", "constraint", "default", "not", "null", "to", "expression", "identity", "if", "exists", "cascade", "restrict", "attribute", "value"}, word) {
			word = strings.ToUpper(word)
		}
		words = append(words, word)
	}
	return strings.Join(words, " ")
}

type sqlKind int

const (
	sqlWord   sqlKind = iota // in lower case, as Postgres reads it
	sqlQuoted                // a name in double quotes
	sqlString                // in single quotes
	sqlDollar                // between $$ and $$, or $name$ and $name$
	sqlComment
	sqlSign // one character
)

type sqlToken struct {
	kind sqlKind
	text string // without quotes
	line int    // on which the text starts
	// alone is for a comment with nothing before it on its line.
	alone bool
}

func (t sqlToken) is(text string) bool {
	return (t.kind == sqlWord || t.kind == sqlSign) && t.text == text
}

var safeComment = regexp.MustCompile(`(?i)^--\s*safe:\s*[^\s<]`) // not <why>, copied as it is

// saysSafe leaves out a comment behind a statement on the same line, because it would
// count for the next one.
func (t sqlToken) saysSafe() bool {
	return t.kind == sqlComment && t.alone && safeComment.MatchString(t.text)
}

func withoutComments(tokens []sqlToken) []sqlToken {
	return slices.DeleteFunc(slices.Clone(tokens), func(t sqlToken) bool { return t.kind == sqlComment })
}

var gooseDirection = regexp.MustCompile(`(?i)^--\s*\+goose\s+(up|down)\b`)

// upPart leaves out what goose would only run to go back, which the app never does.
func upPart(tokens []sqlToken) (up []sqlToken) {
	down := false
	for _, t := range tokens {
		if m := gooseDirection.FindStringSubmatch(t.text); m != nil && t.kind == sqlComment {
			down = strings.EqualFold(m[1], "down")
		}
		if !down {
			up = append(up, t)
		}
	}
	return up
}

var (
	sqlName     = regexp.MustCompile(`^[\pL_][\pL\pN_$]*|^\pN[\pL\pN_.]*`)
	dollarQuote = regexp.MustCompile(`^\$(?:[\pL_][\pL\pN_]*)?\$`)
)

// readSQL takes a text apart as Postgres does. What is not closed goes on to the end.
func readSQL(text string, line int) (tokens []sqlToken) {
	alone := true
	for text != "" {
		t, size := sqlToken{line: line, alone: alone}, 1
		word := sqlName.FindString(text)
		dollar := dollarQuote.FindString(text)
		switch {
		case text[0] == ' ' || text[0] == '\t' || text[0] == '\r' || text[0] == '\n' || text[0] == '\f' || text[0] == '\v':
			if text[0] == '\n' {
				line++
				alone = true
			}
			text = text[1:]
			continue
		case strings.HasPrefix(text, "--"):
			t.kind = sqlComment
			if size = strings.IndexByte(text, '\n'); size < 0 {
				size = len(text)
			}
			t.text = text[:size]
		case strings.HasPrefix(text, "/*"):
			t.kind, size = sqlComment, blockComment(text)
			t.text = text[:size]
		case dollar != "":
			t.kind = sqlDollar
			body, _, closed := strings.Cut(text[len(dollar):], dollar)
			if size = len(dollar) + len(body); closed {
				size += len(dollar)
			}
			t.text = body
		case (word == "e" || word == "E") && strings.HasPrefix(text[1:], "'"):
			t.kind, size = sqlString, 1+quotedLength(text[1:], true)
		case text[0] == '\'':
			t.kind, size = sqlString, quotedLength(text, false)
		case text[0] == '"':
			t.kind, size = sqlQuoted, quotedLength(text, false)
			t.text = strings.ReplaceAll(strings.Trim(text[:size], `"`), `""`, `"`)
		case word != "":
			t.text, size = strings.ToLower(word), len(word)
		default:
			t.kind = sqlSign
			t.text = text[:1]
		}
		tokens = append(tokens, t)
		line += strings.Count(text[:size], "\n")
		text, alone = text[size:], false
	}
	return tokens
}

// quotedLength returns the length of a text in quotes. A doubled quote is part of it, and with
// escapes also one after a backslash.
func quotedLength(text string, escapes bool) int {
	for i := 1; i < len(text); i++ {
		switch {
		case escapes && text[i] == '\\':
			i++
		case text[i] == text[0]:
			if i+1 < len(text) && text[i+1] == text[0] {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(text)
}

// blockComment returns the length of a comment, which can hold others.
func blockComment(text string) int {
	depth := 0
	for i := 0; i < len(text)-1; i++ {
		switch text[i : i+2] {
		case "/*":
			depth++
			i++
		case "*/":
			depth--
			i++
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(text)
}
