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
		m := migrationReader{file: name, made: map[string]bool{}, columns: map[string]bool{}, dropped: map[string]bool{}}
		m.read(upPart(readSQL(string(content), 1)), false)
		found = append(found, m.found...)
	}
	return found, nil
}

// migrationReader goes through the statements of one file in their order.
type migrationReader struct {
	file  string
	found []unsafeChange
	// made is what this file has made so far, which no old version uses, such as "TABLE a".
	made map[string]bool
	// columns are those that the file adds to an old table, as table.column, and whether
	// they have a default by now.
	columns map[string]bool
	// dropped are the constraints that the file drops, as table.constraint.
	dropped map[string]bool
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
	if first < 0 {
		return
	}
	if slices.ContainsFunc(tokens[:first], sqlToken.saysSafe) {
		// It is still read, for what it makes and drops.
		defer func(before []unsafeChange) { m.found = before }(m.found)
	}
	s := sqlStatement{tokens: tokens[first:]}
	line := s.tokens[0].line
	switch {
	case s.take("create"):
		m.create(sqlStatement{withoutComments(s.tokens)}, line)
	case s.take("drop"):
		m.drop(s, line)
	case s.take("alter"):
		m.alter(s)
	case s.starts("truncate"), s.starts("delete"), s.starts("update"):
		m.rows(s)
	case s.take("with"): // it can change rows in any of its parts
		for i := range s.tokens {
			m.rows(sqlStatement{s.tokens[i:]})
		}
	case s.take("do"):
		if s.take("language") {
			s.next()
		}
		for _, t := range s.tokens {
			switch t.kind {
			case sqlDollar:
				m.read(readSQL(t.text, t.line), true)
			case sqlString:
				m.add(line, "DO with its code in single quotes cannot be checked: put it between $$ and $$")
			}
		}
	case inBlock && s.take("execute"):
		m.add(line, "EXECUTE runs SQL that this check cannot read")
	}
}

// create notes what a statement makes. It is unsafe only as a unique index on an old table.
func (m *migrationReader) create(s sqlStatement, line int) {
	if s.take("or", "replace") {
		return // it may be an old one
	}
	temporary, unique := false, false
	for {
		switch {
		case s.takeAny("temp", "temporary"):
			temporary = true
		case s.take("unique"):
			unique = true
		case s.takeAny("global", "local", "unlogged", "recursive", "constraint", "trusted", "procedural"):
		default:
			m.createKind(s, line, temporary, unique)
			return
		}
	}
}

func (m *migrationReader) createKind(s sqlStatement, line int, temporary, unique bool) {
	kind := s.kind()
	if kind == "" {
		return
	}
	s.take("concurrently")
	mayBeOld := s.take("if", "not", "exists")
	name := ""
	if !s.starts("on") { // an index needs no name
		name = s.name()
	}
	if unique {
		on := s
		for len(on.tokens) > 0 && !on.take("on") {
			on.next()
		}
		on.take("only")
		table := on.name()
		for len(on.tokens) > 0 && !on.starts("(") {
			on.next()
		}
		if !m.isMade("TABLE", table) && !m.anyNew(table, on.inBrackets()) {
			m.add(line, refuses("UNIQUE INDEX", table))
		}
	}
	if mayBeOld || name == "" {
		return
	}
	switch {
	case ofTable(kind):
		for len(s.tokens) > 0 && !s.take("on") {
			s.next()
		}
		m.made[kind+" "+name+" ON "+usual(s.name())] = true
	case temporary: // public.a is then still the old one
		m.made[kind+" "+name] = true
	default:
		m.make(kind, name)
	}
}

// ofTable says whether two tables can each have one with the same name.
func ofTable(kind string) bool { return kind == "TRIGGER" || kind == "POLICY" || kind == "RULE" }

func (m *migrationReader) make(kind, name string) {
	m.made[kind+" "+name] = true
	if name = usual(name); !strings.Contains(name, ".") {
		m.made[kind+" "+name], m.made[kind+" public."+name] = true, true
	}
}

func (m *migrationReader) forget(kind, name string) {
	for _, known := range []string{name, usual(name), "public." + name} {
		delete(m.made, kind+" "+known)
	}
}

func (m *migrationReader) isMade(kind, name string) bool { return m.made[kind+" "+name] }

// usual is the name without the schema public, which is the usual one.
func usual(name string) string { return strings.TrimPrefix(name, "public.") }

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
		key, of := name, ""
		if ofTable(kind) && s.take("on") {
			of = s.name()
			key += " ON " + usual(of)
		}
		if !m.isMade(kind, key) && !m.isMade("TABLE", of) {
			m.add(line, "DROP "+kind+" "+usual(name)+": the old version may still use it")
		}
		m.forget(kind, key)
		if !s.take(",") {
			return
		}
	}
}

// rows finds statements that change every row of an old table. What is new in the file has
// no rows that the old version needs.
func (m *migrationReader) rows(s sqlStatement) {
	if len(s.tokens) == 0 {
		return
	}
	line := s.tokens[0].line
	const every = ": it changes every row, and the old version may need what is there; add a WHERE, or before you write \"-- safe\", check that no version that runs reads the old values"
	switch {
	case s.take("truncate"):
		s.take("table")
		for {
			s.take("only")
			if table := s.name(); !m.isMade("TABLE", table) {
				m.add(line, "TRUNCATE "+usual(table)+every)
			}
			s.take("*")
			if !s.take(",") {
				return
			}
		}
	case s.take("delete", "from"):
		s.take("only")
		if table := s.name(); !m.isMade("TABLE", table) && !s.hasWhere() {
			m.add(line, "DELETE of "+usual(table)+" without WHERE"+every)
		}
	case s.take("update"):
		s.take("only")
		table := s.name()
		s.take("*")
		if !s.starts("set") { // another name for the table
			s.take("as")
			s.next()
		}
		// Not so in ON CONFLICT DO UPDATE, or in SELECT ... FOR UPDATE.
		if s.take("set") && !m.isMade("TABLE", table) && !s.hasWhere() {
			m.add(line, "UPDATE of "+usual(table)+" without WHERE"+every)
		}
	}
}

// hasWhere leaves out the WHERE of what is in brackets, and ends where they close.
func (s sqlStatement) hasWhere() bool {
	for len(s.tokens) > 0 && !s.starts(")") {
		if s.brackets() {
			continue
		}
		if s.next().is("where") {
			return true
		}
	}
	return false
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
	isNew := m.isMade(kind, table) || m.isMade("TABLE", of)
	table = usual(table)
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
	case a.starts("drop") && m.dropConstraint(table, a):
		return ""
	case a.take("drop"):
		return "DROP " + a.rest() + " of " + table + ": the old version may still use it"
	case a.take("rename"):
		whole := !slices.ContainsFunc([]string{"column", "constraint", "attribute", "value"}, a.starts)
		if renamed := a; whole && renamed.take("to") && isNew {
			m.forget(kind, table)
			m.make(kind, renamed.name())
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
		if text, ok := m.addConstraint(table, a); ok {
			return text
		}
		if kind == "TABLE" && !isNew {
			return m.addColumn(table, a)
		}
	}
	return ""
}

// dropConstraint notes the name, so that a CHECK can be replaced. The old version can do
// without a constraint, because everything it writes is still allowed. Only an ON CONFLICT
// that names a UNIQUE one would fail.
func (m *migrationReader) dropConstraint(table string, a sqlStatement) bool {
	if !a.take("drop", "constraint") {
		return false
	}
	a.take("if", "exists")
	m.dropped[table+"."+a.name()] = true
	return true
}

// addConstraint reports whether this is one, and what is unsafe about it. If the rows that
// are there break it, the migration fails and nothing is lost. The danger is what the old
// version writes afterwards.
func (m *migrationReader) addConstraint(table string, a sqlStatement) (text string, ok bool) {
	name := ""
	if a.take("constraint") {
		name = a.name()
	}
	switch {
	case a.take("not", "null"):
		return "NOT NULL for " + table + "." + a.name() + ": the old version may still leave it empty", true
	case a.take("primary", "key"):
		if columns := names(a.inBrackets()); len(columns) > 0 && !slices.ContainsFunc(columns, func(c string) bool { return !m.columns[table+"."+c] }) {
			return "", true // they are new, and have a default
		}
		return refuses("PRIMARY KEY", table) + ", nor leaves one of its columns empty", true
	case a.take("unique"):
		for len(a.tokens) > 0 && !a.starts("(") { // NULLS NOT DISTINCT, or USING INDEX
			a.next()
		}
		if m.anyNew(table, a.inBrackets()) {
			return "", true
		}
		return refuses("UNIQUE", table), true
	case a.take("foreign", "key"):
		if m.anyNew(table, a.inBrackets()) {
			return "", true
		}
		return refuses("FOREIGN KEY", table), true
	case a.take("check"):
		columns := names(a.inBrackets())
		isOld := func(c string) bool { _, isNew := m.columns[table+"."+c]; return !isNew }
		if m.dropped[table+"."+name] || len(columns) > 0 && !slices.ContainsFunc(columns, isOld) {
			return "", true
		}
		return refuses("CHECK", table), true
	case a.take("exclude", "using"), a.starts("exclude") && len(a.tokens) > 1 && a.tokens[1].is("("):
		return refuses("EXCLUDE", table), true
	}
	return "", false
}

// refuses is the message about a new rule for what is in an old table.
func refuses(what, table string) string {
	return "a new " + what + " on " + usual(table) + ": the old version may still write what it refuses; before you write \"-- safe\", check that no version that runs does so"
}

// anyNew says whether one of the names is that of a column that this file adds. The old
// version leaves it empty or at its default, whatever it writes into the others.
func (m *migrationReader) anyNew(table string, tokens []sqlToken) bool {
	return slices.ContainsFunc(names(tokens), func(c string) bool { _, isNew := m.columns[usual(table)+"."+c]; return isNew })
}

// notNames are words in the condition of a CHECK that are no columns.
var notNames = []string{"and", "or", "not", "is", "null", "true", "false", "in", "between", "like", "ilike", "similar", "to", "distinct", "from", "any", "all", "array",
	"case", "when", "then", "else", "end"}

// names are the columns in a list or a condition, as far as one can tell without Postgres.
func names(tokens []sqlToken) (columns []string) {
	tokens = withoutComments(tokens)
	for i, t := range tokens {
		isFunction := i+1 < len(tokens) && tokens[i+1].is("(")
		isType := i > 0 && tokens[i-1].is(":") // after ::
		switch {
		case t.kind == sqlQuoted:
			columns = append(columns, t.text)
		case t.kind == sqlWord && !isFunction && !isType && !slices.Contains(notNames, t.text) && (t.text[0] < '0' || t.text[0] > '9'):
			columns = append(columns, t.text)
		}
	}
	return columns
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
		if a.startsNull() {
			return "SET DEFAULT NULL of " + column + ", which drops the default: the old version may rely on it"
		}
		if added {
			m.columns[column] = true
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

func (m *migrationReader) addColumn(table string, a sqlStatement) string {
	a.take("column")
	mayBeOld := a.take("if", "not", "exists")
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
			filled = !a.startsNull()
		case a.take("generated"):
			filled = true
		default:
			a.next()
		}
	}
	if !mayBeOld {
		m.columns[table+"."+name] = filled
	}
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

// startsNull also finds a NULL in brackets.
func (s sqlStatement) startsNull() bool {
	for s.take("(") {
	}
	return s.starts("null")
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

// name takes a name, maybe with its schema.
func (s *sqlStatement) name() string {
	name := s.next().text
	for s.take(".") {
		name += "." + s.next().text
	}
	return name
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

// inBrackets is brackets, and returns what it took.
func (s *sqlStatement) inBrackets() []sqlToken {
	before := s.tokens
	if !s.brackets() {
		return nil
	}
	return before[:len(before)-len(s.tokens)]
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
		// Behind something else on its line, it says nothing to goose.
		if m := gooseDirection.FindStringSubmatch(t.text); m != nil && t.kind == sqlComment && t.alone {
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
