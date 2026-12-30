package migrate

import (
	"fmt"
	"regexp"
	"strings"
)

// Violation is one rule a file breaks.
type Violation struct {
	Version string
	Rule    string
	Stmt    string // the offending statement, shortened
}

func (v Violation) String() string { return fmt.Sprintf("%s: %s: %s", v.Version, v.Rule, v.Stmt) }

// Lint checks a file against the expand-only rules of agentmanager/UPGRADE.md
// §4.2. Old and new code run on the same database during a rollout (and after
// a rollback), so a file after the legacy ones may only add: tables, nullable or
// defaulted columns, indexes, NOT VALID constraints, triggers, functions,
// grants. A file named *_contract.sql may do the rest, but must say from
// which version on: `-- contract: requires >= <version>`.
//
// The legacy files are exempt: they ran long before the runner.
func Lint(m Migration) []Violation {
	if m.Legacy() {
		return nil
	}
	var out []Violation
	add := func(rule, stmt string) {
		if len(stmt) > 90 {
			stmt = stmt[:90] + "…"
		}
		out = append(out, Violation{Version: m.Version, Rule: rule, Stmt: stmt})
	}
	stmts := splitStatements(m.SQL)
	lintTransactions(m, stmts, add)
	if m.Contract {
		if !contractHeader.MatchString(m.SQL) {
			add("a _contract file must say `-- contract: requires >= <version>`", m.Version)
		}
		return out
	}
	created := createdTables(stmts)
	for _, s := range stmts {
		lintStatement(s, created, add)
	}
	return out
}

// lintTransactions checks what the runner's transaction wrapping depends on:
// no transaction control inside a file, and concurrent indexes only in a file
// of their own.
func lintTransactions(m Migration, stmts []stmt, add func(rule, stmt string)) {
	// The runner owns the transaction; a file that opens or ends one would
	// make the runner's rollback a lie.
	for _, s := range stmts {
		if txControl.MatchString(s.text) {
			add("no begin/commit/rollback: the runner wraps the file in a transaction", s.text)
		}
	}
	if m.NoTx {
		if len(stmts) != 1 {
			add("a no-transaction file is exactly one statement", fmt.Sprintf("%d statements", len(stmts)))
		}
		return
	}
	for _, s := range stmts {
		if strings.HasPrefix(s.text, "create index concurrently") || strings.HasPrefix(s.text, "create unique index concurrently") {
			add("create index concurrently needs a file of its own marked `"+noTxMarker+"`", s.text)
		}
	}
}

// createdTables are the tables created in this very file: nothing old can be
// reading them.
func createdTables(stmts []stmt) map[string]bool {
	created := map[string]bool{}
	for _, s := range stmts {
		if t := createTable.FindStringSubmatch(s.text); t != nil {
			created[unquote(t[1])] = true
		}
	}
	return created
}

var alterKinds = regexp.MustCompile(`^alter (?:table|view|type|index|policy|sequence|function|schema)`)

func lintStatement(s stmt, created map[string]bool, add func(rule, stmt string)) {
	t := s.text
	switch {
	case strings.HasPrefix(t, "drop index"):
		// an index only ever helps speed; old code works without it.
	case strings.HasPrefix(t, "drop "):
		add("drop is a contract step (name the file *_contract.sql)", t)
	case strings.HasPrefix(t, "truncate"):
		add("truncate is a contract step", t)
	case alterKinds.MatchString(t):
		lintAlter(t, created, add)
	case strings.HasPrefix(t, "do ") || t == "do":
		if danger.MatchString(s.body) {
			add("a DO block may not drop, rename or truncate", s.body)
		}
	}
}

var (
	txControl   = regexp.MustCompile(`^(begin|commit|rollback|end|start transaction|abort|savepoint|release)\b`)
	createTable = regexp.MustCompile(`^create (?:unlogged |temp |temporary )?table (?:if not exists )?("[^"]+"|[\w.]+)`)
	danger      = regexp.MustCompile(`\b(drop|rename|truncate)\b`)
	alterTable  = regexp.MustCompile(`^alter table (?:if exists )?(?:only )?("[^"]+"|[\w.]+)`)
	addCol      = regexp.MustCompile(`^add (?:column )?(?:if not exists )?`)
	renameRe    = regexp.MustCompile(`\brename\b`)
	setType     = regexp.MustCompile(`\balter (?:column )?\S+ (?:set data )?type\b`)
)

func lintAlter(t string, created map[string]bool, add func(rule, stmt string)) {
	if renameRe.MatchString(t) {
		add("rename is a contract step", t)
		return
	}
	if strings.HasPrefix(t, "alter type") {
		// ADD VALUE only widens an enum; anything else changes meaning.
		if !strings.Contains(t, " add value") {
			add("alter type is a contract step (only ADD VALUE expands)", t)
		}
		return
	}
	if !strings.HasPrefix(t, "alter table") {
		return
	}
	table := ""
	if m := alterTable.FindStringSubmatch(t); m != nil {
		table = unquote(m[1])
	}
	if created[table] {
		return
	}
	if setType.MatchString(t) {
		add("alter column type is a contract step", t)
	}
	for _, act := range splitTopLevel(afterTableName(t)) {
		lintAction(strings.TrimSpace(act), t, add)
	}
}

var constraintAdds = regexp.MustCompile(`^add (?:constraint|check|foreign key|unique|primary key)`)

// lintAction checks one comma-separated action of an ALTER TABLE; t is the
// whole statement, which is what a violation shows.
func lintAction(act, t string, add func(rule, stmt string)) {
	switch {
	case strings.HasPrefix(act, "drop "):
		add("drop is a contract step (name the file *_contract.sql)", t)
	case strings.Contains(act, " set not null"):
		add("set not null on an existing column is a contract step (use a NOT VALID check, then validate)", t)
	case constraintAdds.MatchString(act):
		isCheckOrFK := strings.Contains(act, "check") || strings.Contains(act, "foreign key") || strings.Contains(act, "references")
		if isCheckOrFK && !strings.Contains(act, "not valid") {
			add("add constraint must be NOT VALID, validated in a later file", t)
		}
	case addCol.MatchString(act):
		if strings.Contains(act, "not null") && !strings.Contains(act, "default") && !strings.Contains(act, "generated") {
			add("add column … not null needs a default (or be nullable)", t)
		}
	}
}

// afterTableName returns the comma-separated action list of an ALTER TABLE.
func afterTableName(t string) string {
	m := alterTable.FindString(t)
	return strings.TrimSpace(strings.TrimPrefix(t, m))
}

// splitTopLevel splits on commas outside parentheses.
func splitTopLevel(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

func unquote(s string) string { return strings.Trim(s, `"`) }

type stmt struct {
	text string // lowercased, whitespace collapsed, string literals and dollar bodies blanked
	body string // dollar-quoted bodies, lowercased (for DO blocks)
}

// splitStatements cuts SQL at semicolons that are not inside a comment, a
// quoted string, a quoted identifier or a dollar-quoted body.
func splitStatements(sql string) []stmt {
	sp := &splitter{sql: sql}
	for sp.i < len(sql) {
		sp.step()
	}
	sp.flush()
	return sp.out
}

// splitter walks the SQL once; each method consumes one kind of token.
type splitter struct {
	sql       string
	i         int
	cur, body strings.Builder
	out       []stmt
}

func (sp *splitter) at(prefix string) bool { return strings.HasPrefix(sp.sql[sp.i:], prefix) }

func (sp *splitter) flush() {
	t := strings.Join(strings.Fields(strings.ToLower(sp.cur.String())), " ")
	if t != "" {
		sp.out = append(sp.out, stmt{text: t, body: strings.ToLower(sp.body.String())})
	}
	sp.cur.Reset()
	sp.body.Reset()
}

func (sp *splitter) step() {
	switch c := sp.sql[sp.i]; {
	case sp.at("--"):
		for sp.i < len(sp.sql) && sp.sql[sp.i] != '\n' {
			sp.i++
		}
	case sp.at("/*"):
		sp.blockComment()
	case c == '\'':
		sp.stringLiteral()
	case c == '"':
		sp.quotedIdent()
	case c == '$':
		sp.dollarBody()
	case c == ';':
		sp.flush()
		sp.i++
	default:
		sp.cur.WriteByte(c)
		sp.i++
	}
}

func (sp *splitter) blockComment() {
	if end := strings.Index(sp.sql[sp.i+2:], "*/"); end < 0 {
		sp.i = len(sp.sql)
	} else {
		sp.i += end + 4
	}
	sp.cur.WriteByte(' ')
}

// stringLiteral skips a '...' string (doubled quotes escape) and keeps an
// empty one in its place.
func (sp *splitter) stringLiteral() {
	sp.i++
	for sp.i < len(sp.sql) {
		if sp.sql[sp.i] == '\'' {
			if sp.i+1 < len(sp.sql) && sp.sql[sp.i+1] == '\'' {
				sp.i += 2
				continue
			}
			break
		}
		sp.i++
	}
	sp.i++
	sp.cur.WriteString("''")
}

func (sp *splitter) quotedIdent() {
	j := sp.i + 1
	for j < len(sp.sql) && sp.sql[j] != '"' {
		j++
	}
	if j < len(sp.sql) {
		j++
	}
	sp.cur.WriteString(sp.sql[sp.i:j])
	sp.i = j
}

// dollarBody moves a $tag$...$tag$ body into body (for DO blocks) and leaves
// $$ in the statement; a lone $ is an ordinary character.
func (sp *splitter) dollarBody() {
	tag := dollarTag(sp.sql[sp.i:])
	if tag == "" {
		sp.cur.WriteByte('$')
		sp.i++
		return
	}
	rest := sp.sql[sp.i+len(tag):]
	if end := strings.Index(rest, tag); end < 0 {
		sp.body.WriteString(rest)
		sp.i = len(sp.sql)
	} else {
		sp.body.WriteString(rest[:end])
		sp.body.WriteByte('\n')
		sp.i += len(tag) + end + len(tag)
	}
	sp.cur.WriteString("$$")
}

// dollarTag returns "$tag$" if s starts with one.
func dollarTag(s string) string {
	for j := 1; j < len(s); j++ {
		ch := s[j]
		if ch == '$' {
			return s[:j+1]
		}
		if !(ch == '_' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' && j > 1) {
			return ""
		}
	}
	return ""
}
