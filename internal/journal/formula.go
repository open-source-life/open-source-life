package journal

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/open-source-life/open-source-life/internal/model"
)

const (
	maxFormulaLen   = 2048
	maxFormulaDepth = 64
	maxFormulaSteps = 5000
)

// LiveRecord captures a single stream or collector-metric observation clipped to a week or day window.
type LiveRecord struct {
	RecordID   string
	StreamID   string
	SourceKey  string // StreamID for base stream records; "stream:metric" for collector metrics
	Day        int    // 1..7 (Mon..Sun in journal time zone)
	Start      time.Time
	End        time.Time
	HasEnd     bool
	Duration   float64 // Seconds when timed
	Value      *float64
	Unit       string
	Title      string
	Text       string
	Payload    model.Object
	Provenance model.Object
}

// WeekDataset holds all non-hypothesis live records for an ISO week.
type WeekDataset struct {
	Edges       [8]time.Time
	Now         time.Time
	WeekRecords []LiveRecord
	DayRecords  [7][]LiveRecord
}

// FormulaMetricResult summarizes a single metric's live evaluation.
type FormulaMetricResult struct {
	Key               string       `json:"key"`
	Scope             string       `json:"scope"`
	Value             *float64     `json:"value"`
	Values            []*float64   `json:"values,omitempty"`
	ReferencedSources []string     `json:"referencedSources,omitempty"`
	MatchedRecords    []LiveRecord `json:"-"`
	Error             string       `json:"error,omitempty"`
}

// FormulaExpr is a parsed, immutable formula AST.
type FormulaExpr struct {
	raw  string
	root fNode
}

// ParseFormula parses and validates a universal hypothesis metric formula.
func ParseFormula(raw string) (*FormulaExpr, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, fmt.Errorf("formula is empty")
	}
	if len(trimmed) > maxFormulaLen {
		return nil, fmt.Errorf("formula exceeds %d characters", maxFormulaLen)
	}
	tokens, err := tokenizeFormula(trimmed)
	if err != nil {
		return nil, err
	}
	p := &formulaParser{tokens: tokens}
	root, err := p.parseExpr(0)
	if err != nil {
		return nil, err
	}
	if p.peek().kind != tokEOF {
		return nil, fmt.Errorf("unexpected token %q at position %d", p.peek().text, p.peek().pos)
	}
	if err := validateFormulaNode(root); err != nil {
		return nil, err
	}
	return &FormulaExpr{raw: trimmed, root: root}, nil
}

// ExtractFormulaSources returns unique explicit stream/metric keys referenced by a formula (excluding "*").
func ExtractFormulaSources(raw string) []string {
	expr, err := ParseFormula(raw)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	var walk func(n fNode)
	walk = func(n fNode) {
		switch x := n.(type) {
		case *fUnary:
			walk(x.x)
		case *fBinary:
			walk(x.left)
			walk(x.right)
		case *fCall:
			fn := strings.ToLower(x.name)
			if isStreamAggFunc(fn) {
				for _, arg := range x.args {
					if s, ok := arg.(*fString); ok {
						k := strings.TrimSpace(s.val)
						if k != "" && k != "*" && !seen[k] {
							seen[k] = true
							out = append(out, k)
						}
					}
				}
			}
			for _, arg := range x.args {
				walk(arg)
			}
		}
	}
	walk(expr.root)
	return out
}

// extractFilteredFormulaSources returns explicit source keys (excluding "*") that appear
// in at least one filtered stream-aggregation call within the evaluated value branches.
func extractFilteredFormulaSources(root fNode) map[string]bool {
	out := map[string]bool{}
	var walk func(n fNode)
	walk = func(n fNode) {
		switch x := n.(type) {
		case *fUnary:
			walk(x.x)
		case *fBinary:
			walk(x.left)
			walk(x.right)
		case *fCall:
			fn := strings.ToLower(x.name)
			if fn == "if" && len(x.args) == 3 {
				walk(x.args[1])
				walk(x.args[2])
				return
			}
			if isStreamAggFunc(fn) {
				var sources []string
				hasFilter := false
				for _, arg := range x.args {
					switch a := arg.(type) {
					case *fString:
						k := strings.TrimSpace(a.val)
						if k != "" && k != "*" {
							sources = append(sources, k)
						}
					case *fBinary:
						if id, ok := a.left.(*fIdent); ok {
							if strings.EqualFold(strings.TrimSpace(id.name), "field") && a.op == tokEq {
								continue
							}
							hasFilter = true
						}
					}
				}
				if hasFilter {
					for _, k := range sources {
						out[k] = true
					}
				}
				return
			}
			for _, arg := range x.args {
				walk(arg)
			}
		}
	}
	walk(root)
	return out
}

// --- Lexer ---

type tokKind int

const (
	tokEOF tokKind = iota
	tokNumber
	tokString
	tokIdent
	tokLParen
	tokRParen
	tokComma
	tokPlus
	tokMinus
	tokStar
	tokSlash
	tokPercent
	tokCaret
	tokEq
	tokNeq
	tokLt
	tokLte
	tokGt
	tokGte
	tokMatch
	tokNotMatch
	tokAnd
	tokOr
	tokNot
)

type fToken struct {
	kind tokKind
	text string
	num  float64
	pos  int
}

func tokenizeFormula(src string) ([]fToken, error) {
	var out []fToken
	i := 0
	n := len(src)
	for i < n {
		c := src[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		start := i
		switch c {
		case '(':
			out = append(out, fToken{kind: tokLParen, text: "(", pos: start})
			i++
		case ')':
			out = append(out, fToken{kind: tokRParen, text: ")", pos: start})
			i++
		case ',':
			out = append(out, fToken{kind: tokComma, text: ",", pos: start})
			i++
		case '+':
			out = append(out, fToken{kind: tokPlus, text: "+", pos: start})
			i++
		case '-':
			out = append(out, fToken{kind: tokMinus, text: "-", pos: start})
			i++
		case '*':
			out = append(out, fToken{kind: tokStar, text: "*", pos: start})
			i++
		case '/':
			out = append(out, fToken{kind: tokSlash, text: "/", pos: start})
			i++
		case '%':
			out = append(out, fToken{kind: tokPercent, text: "%", pos: start})
			i++
		case '^':
			out = append(out, fToken{kind: tokCaret, text: "^", pos: start})
			i++
		case '~':
			out = append(out, fToken{kind: tokMatch, text: "~", pos: start})
			i++
		case '=':
			if i+1 < n && src[i+1] == '=' {
				out = append(out, fToken{kind: tokEq, text: "==", pos: start})
				i += 2
			} else {
				out = append(out, fToken{kind: tokEq, text: "=", pos: start})
				i++
			}
		case '!':
			if i+1 < n && src[i+1] == '=' {
				out = append(out, fToken{kind: tokNeq, text: "!=", pos: start})
				i += 2
			} else if i+1 < n && src[i+1] == '~' {
				out = append(out, fToken{kind: tokNotMatch, text: "!~", pos: start})
				i += 2
			} else {
				out = append(out, fToken{kind: tokNot, text: "!", pos: start})
				i++
			}
		case '<':
			if i+1 < n && src[i+1] == '=' {
				out = append(out, fToken{kind: tokLte, text: "<=", pos: start})
				i += 2
			} else {
				out = append(out, fToken{kind: tokLt, text: "<", pos: start})
				i++
			}
		case '>':
			if i+1 < n && src[i+1] == '=' {
				out = append(out, fToken{kind: tokGte, text: ">=", pos: start})
				i += 2
			} else {
				out = append(out, fToken{kind: tokGt, text: ">", pos: start})
				i++
			}
		case '&':
			if i+1 < n && src[i+1] == '&' {
				out = append(out, fToken{kind: tokAnd, text: "&&", pos: start})
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '&' at position %d (use && or and)", start)
			}
		case '|':
			if i+1 < n && src[i+1] == '|' {
				out = append(out, fToken{kind: tokOr, text: "||", pos: start})
				i += 2
			} else {
				return nil, fmt.Errorf("unexpected '|' at position %d (use || or or)", start)
			}
		case '"', '\'':
			quote := c
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				ch := src[i]
				if ch == '\\' && i+1 < n {
					next := src[i+1]
					switch next {
					case 'n':
						sb.WriteByte('\n')
					case 't':
						sb.WriteByte('\t')
					case '\\', '"', '\'':
						sb.WriteByte(next)
					default:
						sb.WriteByte(next)
					}
					i += 2
					continue
				}
				if ch == quote {
					closed = true
					i++
					break
				}
				sb.WriteByte(ch)
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string starting at position %d", start)
			}
			out = append(out, fToken{kind: tokString, text: sb.String(), pos: start})
		default:
			if (c >= '0' && c <= '9') || (c == '.' && i+1 < n && src[i+1] >= '0' && src[i+1] <= '9') {
				tok, nextIdx, err := scanNumberOrDuration(src, i)
				if err != nil {
					return nil, err
				}
				out = append(out, tok)
				i = nextIdx
				continue
			}
			if isIdentStart(rune(c)) {
				i++
				for i < n && isIdentPart(rune(src[i])) {
					i++
				}
				word := src[start:i]
				switch strings.ToLower(word) {
				case "and":
					out = append(out, fToken{kind: tokAnd, text: word, pos: start})
				case "or":
					out = append(out, fToken{kind: tokOr, text: word, pos: start})
				case "not":
					out = append(out, fToken{kind: tokNot, text: word, pos: start})
				default:
					out = append(out, fToken{kind: tokIdent, text: word, pos: start})
				}
				continue
			}
			return nil, fmt.Errorf("unexpected character %q at position %d", c, start)
		}
	}
	out = append(out, fToken{kind: tokEOF, pos: n})
	return out, nil
}

func isIdentStart(r rune) bool {
	return r == '_' || unicode.IsLetter(r)
}

func isIdentPart(r rune) bool {
	return r == '_' || r == '.' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func scanNumberOrDuration(src string, start int) (fToken, int, error) {
	n := len(src)
	i := start
	readNum := func() (float64, bool) {
		s := i
		hasDigit := false
		for i < n && src[i] >= '0' && src[i] <= '9' {
			hasDigit = true
			i++
		}
		if i < n && src[i] == '.' {
			i++
			for i < n && src[i] >= '0' && src[i] <= '9' {
				hasDigit = true
				i++
			}
		}
		if !hasDigit {
			i = s
			return 0, false
		}
		// Scientific notation only when not followed by duration unit
		if i < n && (src[i] == 'e' || src[i] == 'E') {
			save := i
			i++
			if i < n && (src[i] == '+' || src[i] == '-') {
				i++
			}
			expDigits := false
			for i < n && src[i] >= '0' && src[i] <= '9' {
				expDigits = true
				i++
			}
			if !expDigits {
				i = save
			}
		}
		val, err := strconv.ParseFloat(src[s:i], 64)
		if err != nil || !isFinite(val) {
			return 0, false
		}
		return val, true
	}

	first, ok := readNum()
	if !ok {
		return fToken{}, start, fmt.Errorf("invalid number at position %d", start)
	}

	unitMultiplier := func(ch byte) (float64, bool) {
		switch ch {
		case 'd', 'D':
			return 86400, true
		case 'h', 'H':
			return 3600, true
		case 'm', 'M':
			return 60, true
		case 's', 'S':
			return 1, true
		default:
			return 0, false
		}
	}

	// Check if attached to a duration unit (e.g. 6h, 30m, 1h30m, 1h30m15s, 45s)
	isUnitBoundary := func(idx int) bool {
		if idx >= n {
			return true
		}
		r := rune(src[idx])
		return !unicode.IsLetter(r) && r != '_'
	}
	if i < n {
		if mult, isUnit := unitMultiplier(src[i]); isUnit && isUnitBoundary(i+1) {
			total := first * mult
			i++
			for i < n && src[i] >= '0' && src[i] <= '9' {
				save := i
				part, ok := readNum()
				if !ok || i >= n {
					i = save
					break
				}
				m2, isU2 := unitMultiplier(src[i])
				if !isU2 || !isUnitBoundary(i+1) {
					i = save
					break
				}
				total += part * m2
				i++
			}
			return fToken{kind: tokNumber, text: src[start:i], num: total, pos: start}, i, nil
		}
	}

	return fToken{kind: tokNumber, text: src[start:i], num: first, pos: start}, i, nil
}

// --- AST & Parser ---

type fNode interface{ fNodeMarker() }

type fNumber struct{ val float64 }
type fString struct{ val string }
type fNull struct{}
type fIdent struct{ name string }
type fUnary struct {
	op tokKind
	x  fNode
}
type fBinary struct {
	op    tokKind
	left  fNode
	right fNode
}
type fCall struct {
	name string
	args []fNode
}

func (*fNumber) fNodeMarker() {}
func (*fString) fNodeMarker() {}
func (*fNull) fNodeMarker()   {}
func (*fIdent) fNodeMarker()  {}
func (*fUnary) fNodeMarker()  {}
func (*fBinary) fNodeMarker() {}
func (*fCall) fNodeMarker()   {}

type formulaParser struct {
	tokens []fToken
	pos    int
}

func (p *formulaParser) peek() fToken {
	if p.pos >= len(p.tokens) {
		return fToken{kind: tokEOF}
	}
	return p.tokens[p.pos]
}

func (p *formulaParser) next() fToken {
	t := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return t
}

func (p *formulaParser) parseExpr(depth int) (fNode, error) {
	if depth > maxFormulaDepth {
		return nil, fmt.Errorf("formula nesting too deep")
	}
	return p.parseOr(depth + 1)
}

func (p *formulaParser) parseOr(depth int) (fNode, error) {
	left, err := p.parseAnd(depth)
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokOr {
		op := p.next().kind
		right, err := p.parseAnd(depth)
		if err != nil {
			return nil, err
		}
		left = &fBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parseAnd(depth int) (fNode, error) {
	left, err := p.parseComparison(depth)
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokAnd {
		op := p.next().kind
		right, err := p.parseComparison(depth)
		if err != nil {
			return nil, err
		}
		left = &fBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parseComparison(depth int) (fNode, error) {
	left, err := p.parseAdd(depth)
	if err != nil {
		return nil, err
	}
	switch p.peek().kind {
	case tokEq, tokNeq, tokLt, tokLte, tokGt, tokGte, tokMatch, tokNotMatch:
		op := p.next().kind
		right, err := p.parseAdd(depth)
		if err != nil {
			return nil, err
		}
		return &fBinary{op: op, left: left, right: right}, nil
	}
	return left, nil
}

func (p *formulaParser) parseAdd(depth int) (fNode, error) {
	left, err := p.parseMul(depth)
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokPlus || p.peek().kind == tokMinus {
		op := p.next().kind
		right, err := p.parseMul(depth)
		if err != nil {
			return nil, err
		}
		left = &fBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parseMul(depth int) (fNode, error) {
	left, err := p.parsePow(depth)
	if err != nil {
		return nil, err
	}
	for p.peek().kind == tokStar || p.peek().kind == tokSlash || p.peek().kind == tokPercent {
		op := p.next().kind
		right, err := p.parsePow(depth)
		if err != nil {
			return nil, err
		}
		left = &fBinary{op: op, left: left, right: right}
	}
	return left, nil
}

func (p *formulaParser) parsePow(depth int) (fNode, error) {
	left, err := p.parseUnary(depth)
	if err != nil {
		return nil, err
	}
	if p.peek().kind == tokCaret {
		p.next()
		right, err := p.parsePow(depth + 1)
		if err != nil {
			return nil, err
		}
		return &fBinary{op: tokCaret, left: left, right: right}, nil
	}
	return left, nil
}

func (p *formulaParser) parseUnary(depth int) (fNode, error) {
	switch p.peek().kind {
	case tokMinus, tokPlus, tokNot:
		op := p.next().kind
		x, err := p.parseUnary(depth + 1)
		if err != nil {
			return nil, err
		}
		return &fUnary{op: op, x: x}, nil
	}
	return p.parsePrimary(depth)
}

func (p *formulaParser) parsePrimary(depth int) (fNode, error) {
	t := p.peek()
	switch t.kind {
	case tokNumber:
		p.next()
		return &fNumber{val: t.num}, nil
	case tokString:
		p.next()
		return &fString{val: t.text}, nil
	case tokLParen:
		p.next()
		inner, err := p.parseExpr(depth + 1)
		if err != nil {
			return nil, err
		}
		if p.peek().kind != tokRParen {
			return nil, fmt.Errorf("expected ')' at position %d", p.peek().pos)
		}
		p.next()
		return inner, nil
	case tokIdent:
		p.next()
		low := strings.ToLower(t.text)
		if p.peek().kind == tokLParen {
			p.next()
			var args []fNode
			if p.peek().kind != tokRParen {
				for {
					arg, err := p.parseExpr(depth + 1)
					if err != nil {
						return nil, err
					}
					args = append(args, arg)
					if p.peek().kind == tokComma {
						p.next()
						continue
					}
					break
				}
			}
			if p.peek().kind != tokRParen {
				return nil, fmt.Errorf("expected ')' after arguments to %s at position %d", t.text, p.peek().pos)
			}
			p.next()
			return &fCall{name: low, args: args}, nil
		}
		switch low {
		case "true":
			return &fNumber{val: 1}, nil
		case "false":
			return &fNumber{val: 0}, nil
		case "null", "empty":
			return &fNull{}, nil
		default:
			return &fIdent{name: t.text}, nil
		}
	default:
		return nil, fmt.Errorf("unexpected token %q at position %d", t.text, t.pos)
	}
}

func isStreamAggFunc(fn string) bool {
	switch fn {
	case "net_time", "net_duration", "raw_time", "duration",
		"sum", "mean", "avg", "min", "max", "median",
		"percentile", "p50", "p90", "p95", "p99", "stddev",
		"first", "last", "count", "count_distinct", "exists", "active_days":
		return true
	default:
		return false
	}
}

func isKnownFunc(fn string) bool {
	if isStreamAggFunc(fn) {
		return true
	}
	switch fn {
	case "days_where",
		"week_sum", "week_mean", "week_avg", "week_min", "week_max",
		"week_median", "week_count", "week_first", "week_last",
		"metric",
		"coalesce", "nz", "if",
		"abs", "round", "floor", "ceil", "sqrt", "clamp":
		return true
	default:
		return false
	}
}

func validateFormulaNode(n fNode) error {
	var check func(node fNode, inFilter bool) error
	check = func(node fNode, inFilter bool) error {
		switch x := node.(type) {
		case *fNumber, *fString, *fNull:
			return nil
		case *fIdent:
			if !inFilter {
				return fmt.Errorf("unknown identifier %q (wrap stream names in quotes, e.g. %q)", x.name, x.name)
			}
			return nil
		case *fUnary:
			return check(x.x, false)
		case *fBinary:
			if err := check(x.left, inFilter); err != nil {
				return err
			}
			return check(x.right, false)
		case *fCall:
			if !isKnownFunc(x.name) {
				return fmt.Errorf("unknown function %q", x.name)
			}
			if isStreamAggFunc(x.name) {
				if len(x.args) == 0 {
					return fmt.Errorf("%s() requires at least one argument", x.name)
				}
				_, firstIsString := x.args[0].(*fString)
				if !firstIsString && !isDualMathFunc(x.name) {
					return fmt.Errorf("%s() first argument must be a quoted stream or metric key, e.g. %s(\"time_entries\")", x.name, x.name)
				}
				if firstIsString {
					for _, arg := range x.args {
						if _, isStr := arg.(*fString); isStr {
							continue
						}
						if _, isNum := arg.(*fNumber); isNum && x.name == "percentile" {
							continue
						}
						if b, ok := arg.(*fBinary); ok {
							if _, isID := b.left.(*fIdent); isID {
								if err := check(b.right, false); err != nil {
									return err
								}
								continue
							}
						}
						return fmt.Errorf("invalid filter argument in %s(): expected source string or predicate like project=\"Study\"", x.name)
					}
					return nil
				}
			}
			for _, arg := range x.args {
				if err := check(arg, false); err != nil {
					return err
				}
			}
			return nil
		}
		return nil
	}
	return check(n, false)
}

func isDualMathFunc(fn string) bool {
	switch fn {
	case "sum", "mean", "avg", "min", "max", "median":
		return true
	default:
		return false
	}
}

// --- Evaluator ---

type formulaEvalCtx struct {
	dataset         *WeekDataset
	resolveMetric   func(key string, dayIdx int) (*float64, error)
	filteredSources map[string]bool
	onMatch         func(recs []LiveRecord)
	suppressCollect bool
	steps           int
}

func (c *formulaEvalCtx) recordMatches(sources []string, filters []recordFilter, recs []LiveRecord) {
	if c.onMatch == nil || c.suppressCollect || len(recs) == 0 {
		return
	}
	for _, s := range sources {
		if s == "*" {
			return
		}
	}
	if len(filters) == 0 && len(c.filteredSources) > 0 {
		kept := make([]LiveRecord, 0, len(recs))
		for _, r := range recs {
			if c.filteredSources[r.SourceKey] || c.filteredSources[r.StreamID] {
				continue
			}
			kept = append(kept, r)
		}
		if len(kept) == 0 {
			return
		}
		c.onMatch(kept)
		return
	}
	c.onMatch(recs)
}

// evalDay evaluates the expression for a specific day index (0..6) or whole week (dayIdx == -1).
func (e *FormulaExpr) eval(ctx *formulaEvalCtx, dayIdx int) (*float64, error) {
	return ctx.evalNode(e.root, dayIdx)
}

func (c *formulaEvalCtx) tick() error {
	c.steps++
	if c.steps > maxFormulaSteps {
		return fmt.Errorf("formula evaluation limit exceeded")
	}
	return nil
}

func (c *formulaEvalCtx) evalNode(node fNode, dayIdx int) (*float64, error) {
	if err := c.tick(); err != nil {
		return nil, err
	}
	switch x := node.(type) {
	case *fNumber:
		v := x.val
		return &v, nil
	case *fNull:
		return nil, nil
	case *fString:
		return nil, fmt.Errorf("unexpected string literal %q in numeric expression", x.val)
	case *fIdent:
		return nil, fmt.Errorf("unknown identifier %q", x.name)
	case *fUnary:
		val, err := c.evalNode(x.x, dayIdx)
		if err != nil {
			return nil, err
		}
		switch x.op {
		case tokPlus:
			return val, nil
		case tokMinus:
			if val == nil {
				return nil, nil
			}
			v := -*val
			return &v, nil
		case tokNot:
			if val == nil || *val == 0 {
				v := 1.0
				return &v, nil
			}
			v := 0.0
			return &v, nil
		}
	case *fBinary:
		return c.evalBinary(x, dayIdx)
	case *fCall:
		return c.evalCall(x, dayIdx)
	}
	return nil, nil
}

func (c *formulaEvalCtx) evalBinary(x *fBinary, dayIdx int) (*float64, error) {
	// Short-circuit logical operators
	if x.op == tokAnd {
		l, err := c.evalNode(x.left, dayIdx)
		if err != nil {
			return nil, err
		}
		if l == nil || *l == 0 {
			v := 0.0
			return &v, nil
		}
		r, err := c.evalNode(x.right, dayIdx)
		if err != nil {
			return nil, err
		}
		v := 0.0
		if r != nil && *r != 0 {
			v = 1.0
		}
		return &v, nil
	}
	if x.op == tokOr {
		l, err := c.evalNode(x.left, dayIdx)
		if err != nil {
			return nil, err
		}
		if l != nil && *l != 0 {
			v := 1.0
			return &v, nil
		}
		r, err := c.evalNode(x.right, dayIdx)
		if err != nil {
			return nil, err
		}
		v := 0.0
		if r != nil && *r != 0 {
			v = 1.0
		}
		return &v, nil
	}

	l, err := c.evalNode(x.left, dayIdx)
	if err != nil {
		return nil, err
	}
	r, err := c.evalNode(x.right, dayIdx)
	if err != nil {
		return nil, err
	}

	// Null equality checks (e.g. x == null, x != null)
	if x.op == tokEq && (l == nil || r == nil) {
		v := 0.0
		if l == nil && r == nil {
			v = 1.0
		}
		return &v, nil
	}
	if x.op == tokNeq && (l == nil || r == nil) {
		v := 1.0
		if l == nil && r == nil {
			v = 0.0
		}
		return &v, nil
	}

	if l == nil || r == nil {
		return nil, nil
	}
	lv, rv := *l, *r
	var out float64
	switch x.op {
	case tokPlus:
		out = lv + rv
	case tokMinus:
		out = lv - rv
	case tokStar:
		out = lv * rv
	case tokSlash:
		if rv == 0 {
			return nil, nil
		}
		out = lv / rv
	case tokPercent:
		if rv == 0 {
			return nil, nil
		}
		out = math.Mod(lv, rv)
	case tokCaret:
		out = math.Pow(lv, rv)
	case tokEq:
		if lv == rv {
			out = 1
		}
	case tokNeq:
		if lv != rv {
			out = 1
		}
	case tokLt:
		if lv < rv {
			out = 1
		}
	case tokLte:
		if lv <= rv {
			out = 1
		}
	case tokGt:
		if lv > rv {
			out = 1
		}
	case tokGte:
		if lv >= rv {
			out = 1
		}
	default:
		return nil, fmt.Errorf("unsupported binary operator")
	}
	if !isFinite(out) {
		return nil, nil
	}
	out = roundPrecision(out, 12)
	return &out, nil
}

func (c *formulaEvalCtx) evalCall(call *fCall, dayIdx int) (*float64, error) {
	fn := call.name

	// Dual stream/math functions: if first arg is string, dispatch to stream aggregator
	if isStreamAggFunc(fn) {
		if len(call.args) > 0 {
			if _, isStr := call.args[0].(*fString); isStr {
				return c.evalStreamAgg(fn, call.args, dayIdx)
			}
		}
		return c.evalMathAgg(fn, call.args, dayIdx)
	}

	switch fn {
	case "metric":
		if len(call.args) != 1 {
			return nil, fmt.Errorf("metric() expects 1 string argument")
		}
		s, ok := call.args[0].(*fString)
		if !ok || !nonBlank(s.val) {
			return nil, fmt.Errorf("metric() expects a quoted metric key")
		}
		if c.resolveMetric == nil {
			return nil, nil
		}
		return c.resolveMetric(strings.TrimSpace(s.val), dayIdx)

	case "days_where":
		if len(call.args) != 1 {
			return nil, fmt.Errorf("days_where() expects 1 expression argument")
		}
		if !c.weekHasStarted() {
			return nil, nil
		}
		hits := 0.0
		for d := 0; d < 7; d++ {
			v, err := c.evalNode(call.args[0], d)
			if err != nil {
				return nil, err
			}
			if v != nil && *v != 0 {
				hits++
			}
		}
		return &hits, nil

	case "week_sum", "week_mean", "week_avg", "week_min", "week_max",
		"week_median", "week_count", "week_first", "week_last":
		if len(call.args) != 1 {
			return nil, fmt.Errorf("%s() expects 1 expression argument", fn)
		}
		vals := make([]*float64, 7)
		for d := 0; d < 7; d++ {
			v, err := c.evalNode(call.args[0], d)
			if err != nil {
				return nil, err
			}
			vals[d] = v
		}
		mode := strings.TrimPrefix(fn, "week_")
		if mode == "avg" {
			mode = "mean"
		}
		return Summarize(vals, mode), nil

	case "coalesce":
		for _, arg := range call.args {
			v, err := c.evalNode(arg, dayIdx)
			if err != nil {
				return nil, err
			}
			if v != nil {
				return v, nil
			}
		}
		return nil, nil

	case "nz":
		if len(call.args) < 1 || len(call.args) > 2 {
			return nil, fmt.Errorf("nz() expects 1 or 2 arguments")
		}
		v, err := c.evalNode(call.args[0], dayIdx)
		if err != nil {
			return nil, err
		}
		if v != nil {
			return v, nil
		}
		if len(call.args) == 2 {
			return c.evalNode(call.args[1], dayIdx)
		}
		z := 0.0
		return &z, nil

	case "if":
		if len(call.args) != 3 {
			return nil, fmt.Errorf("if() expects 3 arguments: if(cond, then, else)")
		}
		prevSuppress := c.suppressCollect
		c.suppressCollect = true
		cond, err := c.evalNode(call.args[0], dayIdx)
		c.suppressCollect = prevSuppress
		if err != nil {
			return nil, err
		}
		if cond != nil && *cond != 0 {
			return c.evalNode(call.args[1], dayIdx)
		}
		return c.evalNode(call.args[2], dayIdx)

	case "abs":
		if len(call.args) != 1 {
			return nil, fmt.Errorf("abs() expects 1 argument")
		}
		v, err := c.evalNode(call.args[0], dayIdx)
		if err != nil || v == nil {
			return nil, err
		}
		r := math.Abs(*v)
		return &r, nil

	case "floor":
		if len(call.args) != 1 {
			return nil, fmt.Errorf("floor() expects 1 argument")
		}
		v, err := c.evalNode(call.args[0], dayIdx)
		if err != nil || v == nil {
			return nil, err
		}
		r := math.Floor(*v)
		return &r, nil

	case "ceil":
		if len(call.args) != 1 {
			return nil, fmt.Errorf("ceil() expects 1 argument")
		}
		v, err := c.evalNode(call.args[0], dayIdx)
		if err != nil || v == nil {
			return nil, err
		}
		r := math.Ceil(*v)
		return &r, nil

	case "sqrt":
		if len(call.args) != 1 {
			return nil, fmt.Errorf("sqrt() expects 1 argument")
		}
		v, err := c.evalNode(call.args[0], dayIdx)
		if err != nil || v == nil || *v < 0 {
			return nil, err
		}
		r := math.Sqrt(*v)
		return &r, nil

	case "round":
		if len(call.args) < 1 || len(call.args) > 2 {
			return nil, fmt.Errorf("round() expects 1 or 2 arguments")
		}
		v, err := c.evalNode(call.args[0], dayIdx)
		if err != nil || v == nil {
			return nil, err
		}
		dec := 0.0
		if len(call.args) == 2 {
			d, err := c.evalNode(call.args[1], dayIdx)
			if err != nil {
				return nil, err
			}
			if d != nil {
				dec = math.Max(0, math.Min(10, math.Round(*d)))
			}
		}
		factor := math.Pow(10, dec)
		r := math.Round(*v*factor) / factor
		return &r, nil

	case "clamp":
		if len(call.args) != 3 {
			return nil, fmt.Errorf("clamp() expects 3 arguments: clamp(x, min, max)")
		}
		v, err := c.evalNode(call.args[0], dayIdx)
		if err != nil || v == nil {
			return nil, err
		}
		lo, err := c.evalNode(call.args[1], dayIdx)
		if err != nil {
			return nil, err
		}
		hi, err := c.evalNode(call.args[2], dayIdx)
		if err != nil {
			return nil, err
		}
		r := *v
		if lo != nil && r < *lo {
			r = *lo
		}
		if hi != nil && r > *hi {
			r = *hi
		}
		return &r, nil
	}

	return nil, fmt.Errorf("unknown function %q", fn)
}

func (c *formulaEvalCtx) evalMathAgg(fn string, args []fNode, dayIdx int) (*float64, error) {
	vals := make([]*float64, 0, len(args))
	for _, arg := range args {
		v, err := c.evalNode(arg, dayIdx)
		if err != nil {
			return nil, err
		}
		if v != nil {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil, nil
	}
	mode := fn
	if mode == "avg" {
		mode = "mean"
	}
	return Summarize(vals, mode), nil
}

type recordFilter struct {
	key    string
	op     tokKind
	strVal string
	numVal *float64
	re     *regexp.Regexp
}

func (c *formulaEvalCtx) weekHasStarted() bool {
	if c.dataset == nil {
		return false
	}
	if len(c.dataset.WeekRecords) > 0 {
		return true
	}
	return !c.dataset.Now.IsZero() && !c.dataset.Edges[0].After(c.dataset.Now)
}

func (c *formulaEvalCtx) dayHasStarted(dayIdx int) bool {
	if c.dataset == nil {
		return false
	}
	if dayIdx < 0 {
		return c.weekHasStarted()
	}
	if dayIdx >= 7 {
		return false
	}
	if len(c.dataset.DayRecords[dayIdx]) > 0 {
		return true
	}
	return !c.dataset.Now.IsZero() && !c.dataset.Edges[dayIdx].After(c.dataset.Now)
}

func (c *formulaEvalCtx) evalStreamAgg(fn string, args []fNode, dayIdx int) (*float64, error) {
	var sources []string
	var fieldPath string
	var filters []recordFilter
	var pctArg *float64

	for _, arg := range args {
		switch x := arg.(type) {
		case *fString:
			s := strings.TrimSpace(x.val)
			if s != "" {
				sources = append(sources, s)
			}
		case *fNumber:
			if fn == "percentile" {
				v := x.val
				pctArg = &v
			}
		case *fBinary:
			id, ok := x.left.(*fIdent)
			if !ok {
				return nil, fmt.Errorf("invalid filter in %s()", fn)
			}
			key := strings.TrimSpace(id.name)
			if strings.EqualFold(key, "field") && x.op == tokEq {
				if s, ok := x.right.(*fString); ok {
					fieldPath = strings.TrimSpace(s.val)
					continue
				}
				return nil, fmt.Errorf("field=... must be a quoted string in %s()", fn)
			}
			rf := recordFilter{key: key, op: x.op}
			if s, ok := x.right.(*fString); ok {
				rf.strVal = s.val
				if x.op == tokMatch || x.op == tokNotMatch {
					if compiled, err := regexp.Compile("(?i)" + s.val); err == nil {
						rf.re = compiled
					}
				}
			} else {
				prevSuppress := c.suppressCollect
				c.suppressCollect = true
				v, err := c.evalNode(x.right, dayIdx)
				c.suppressCollect = prevSuppress
				if err != nil {
					return nil, err
				}
				rf.numVal = v
				if v != nil {
					rf.strVal = strconv.FormatFloat(*v, 'f', -1, 64)
				}
			}
			filters = append(filters, rf)
		default:
			return nil, fmt.Errorf("unsupported argument in %s()", fn)
		}
	}

	if len(sources) == 0 {
		return nil, fmt.Errorf("%s() requires at least one source", fn)
	}
	if fn == "percentile" && pctArg == nil {
		return nil, fmt.Errorf("percentile() requires a percentile value 0..100, e.g. percentile(\"hr\", 90)")
	}
	if fn == "count_distinct" && fieldPath == "" {
		return nil, fmt.Errorf("count_distinct() requires field=\"...\"")
	}

	// Special case: active_days always inspects all 7 days of the week
	if fn == "active_days" {
		if !c.weekHasStarted() {
			return nil, nil
		}
		days := 0.0
		for d := 0; d < 7; d++ {
			recs := c.matchRecords(sources, filters, d)
			if len(recs) > 0 {
				c.recordMatches(sources, filters, recs)
				days++
			}
		}
		return &days, nil
	}

	recs := c.matchRecords(sources, filters, dayIdx)
	c.recordMatches(sources, filters, recs)

	switch fn {
	case "count":
		if len(recs) == 0 && !c.dayHasStarted(dayIdx) {
			return nil, nil
		}
		v := float64(len(recs))
		return &v, nil

	case "exists":
		if len(recs) == 0 && !c.dayHasStarted(dayIdx) {
			return nil, nil
		}
		v := 0.0
		if len(recs) > 0 {
			v = 1.0
		}
		return &v, nil

	case "count_distinct":
		if len(recs) == 0 && !c.dayHasStarted(dayIdx) {
			return nil, nil
		}
		seen := map[string]bool{}
		for _, r := range recs {
			for _, s := range recordFieldStrings(r, fieldPath) {
				if nonBlank(s) {
					seen[strings.ToLower(strings.TrimSpace(s))] = true
				}
			}
		}
		v := float64(len(seen))
		return &v, nil

	case "net_time", "net_duration":
		intervals := make([]timeInterval, 0, len(recs))
		fallbackDur := 0.0
		hasFallback := false
		for _, r := range recs {
			if r.HasEnd && r.End.After(r.Start) {
				intervals = append(intervals, timeInterval{start: r.Start, end: r.End})
			} else if r.Duration > 0 {
				fallbackDur += r.Duration
				hasFallback = true
			}
		}
		if len(intervals) == 0 && !hasFallback {
			return nil, nil
		}
		v := math.Round(mergedSeconds(intervals) + fallbackDur)
		return &v, nil

	case "raw_time", "duration":
		total := 0.0
		count := 0
		for _, r := range recs {
			if r.HasEnd && r.End.After(r.Start) {
				total += r.End.Sub(r.Start).Seconds()
				count++
			} else if r.Duration > 0 {
				total += r.Duration
				count++
			}
		}
		if count == 0 {
			return nil, nil
		}
		v := math.Round(total)
		return &v, nil
	}

	// Numeric record aggregations: sum, mean, avg, min, max, median, percentile, p50..p99, stddev, first, last
	vals := make([]float64, 0, len(recs))
	for _, r := range recs {
		if v, ok := extractFormulaNumeric(r, sources, fieldPath); ok {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return nil, nil
	}
	switch fn {
	case "sum", "mean", "avg", "min", "max", "first", "last", "median", "p50":
		mode := fn
		if mode == "avg" {
			mode = "mean"
		}
		out := summarizeSlice(vals, mode)
		return &out, nil
	case "p90":
		out := computePercentile(vals, 90)
		return &out, nil
	case "p95":
		out := computePercentile(vals, 95)
		return &out, nil
	case "p99":
		out := computePercentile(vals, 99)
		return &out, nil
	case "percentile":
		p := math.Max(0, math.Min(100, *pctArg))
		out := computePercentile(vals, p)
		return &out, nil
	case "stddev":
		s := 0.0
		for _, v := range vals {
			s += v
		}
		mean := s / float64(len(vals))
		sq := 0.0
		for _, v := range vals {
			d := v - mean
			sq += d * d
		}
		out := roundPrecision(math.Sqrt(sq/float64(len(vals))), 8)
		return &out, nil
	}
	return nil, nil
}

func computePercentile(vals []float64, p float64) float64 {
	sorted := slices.Clone(vals)
	slices.Sort(sorted)
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := (p / 100.0) * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return roundPrecision(sorted[lo], 8)
	}
	frac := idx - float64(lo)
	return roundPrecision(sorted[lo]*(1-frac)+sorted[hi]*frac, 8)
}

func (c *formulaEvalCtx) matchRecords(sources []string, filters []recordFilter, dayIdx int) []LiveRecord {
	if c.dataset == nil {
		return nil
	}
	var pool []LiveRecord
	if dayIdx < 0 {
		pool = c.dataset.WeekRecords
	} else if dayIdx < 7 {
		pool = c.dataset.DayRecords[dayIdx]
	}
	if len(pool) == 0 {
		return nil
	}

	// Build source matcher (supporting exact SourceKey, "*" for base streams, and fallback "stream:field")
	exact := map[string]bool{}
	fallbackStream := map[string]bool{}
	hasWildcard := false
	for _, src := range sources {
		if src == "*" {
			hasWildcard = true
			continue
		}
		exact[src] = true
	}

	// Check if any "stream:field" source has no virtual records, so we can fallback to base stream records
	for src := range exact {
		if idx := strings.IndexByte(src, ':'); idx > 0 {
			found := false
			for _, r := range pool {
				if r.SourceKey == src {
					found = true
					break
				}
			}
			if !found {
				fallbackStream[src[:idx]] = true
			}
		}
	}

	out := make([]LiveRecord, 0, len(pool))
	for _, r := range pool {
		matchedSource := false
		if hasWildcard && r.SourceKey == r.StreamID {
			matchedSource = true
		} else if exact[r.SourceKey] {
			matchedSource = true
		} else if r.SourceKey == r.StreamID && fallbackStream[r.StreamID] {
			matchedSource = true
		}
		if !matchedSource {
			continue
		}
		if !matchesAllFilters(r, filters) {
			continue
		}
		out = append(out, r)
	}
	return out
}

func matchesAllFilters(r LiveRecord, filters []recordFilter) bool {
	for _, f := range filters {
		if !matchesOneFilter(r, f) {
			return false
		}
	}
	return true
}

func matchesOneFilter(r LiveRecord, f recordFilter) bool {
	// Numeric comparison operators
	if f.op == tokLt || f.op == tokLte || f.op == tokGt || f.op == tokGte {
		if f.numVal == nil {
			return false
		}
		rv, ok := recordFieldNumber(r, f.key)
		if !ok {
			return false
		}
		tv := *f.numVal
		switch f.op {
		case tokLt:
			return rv < tv
		case tokLte:
			return rv <= tv
		case tokGt:
			return rv > tv
		case tokGte:
			return rv >= tv
		}
	}

	// Numeric equality if RHS is a number and field has numeric value
	if (f.op == tokEq || f.op == tokNeq) && f.numVal != nil {
		if rv, ok := recordFieldNumber(r, f.key); ok {
			eq := rv == *f.numVal
			if f.op == tokEq {
				return eq
			}
			return !eq
		}
	}

	vals := recordFieldStrings(r, f.key)
	switch f.op {
	case tokEq:
		for _, v := range vals {
			if strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(f.strVal)) {
				return true
			}
		}
		return false
	case tokNeq:
		for _, v := range vals {
			if strings.EqualFold(strings.TrimSpace(v), strings.TrimSpace(f.strVal)) {
				return false
			}
		}
		return true
	case tokMatch:
		for _, v := range vals {
			if f.re != nil {
				if f.re.MatchString(v) {
					return true
				}
			} else if strings.Contains(strings.ToLower(v), strings.ToLower(f.strVal)) {
				return true
			}
		}
		return false
	case tokNotMatch:
		for _, v := range vals {
			if f.re != nil {
				if f.re.MatchString(v) {
					return false
				}
			} else if strings.Contains(strings.ToLower(v), strings.ToLower(f.strVal)) {
				return false
			}
		}
		return true
	}
	return false
}

func lookupNestedAny(obj model.Object, path string) (any, bool) {
	if obj == nil || path == "" {
		return nil, false
	}
	if v, ok := obj[path]; ok && v != nil {
		return v, true
	}
	parts := strings.Split(path, ".")
	var cur any = obj
	for _, part := range parts {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		next, exists := m[part]
		if !exists || next == nil {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func recordFieldAny(r LiveRecord, key string) (any, bool) {
	if v, ok := lookupNestedAny(r.Payload, key); ok {
		return v, true
	}
	if fields := nestedFields(r.Payload); fields != nil {
		if v, ok := lookupNestedAny(fields, key); ok {
			return v, true
		}
	}
	if v, ok := lookupNestedAny(r.Provenance, key); ok {
		return v, true
	}
	if strings.EqualFold(key, "tag") {
		return recordFieldAny(r, "tags")
	}
	return nil, false
}

func recordFieldNumber(r LiveRecord, key string) (float64, bool) {
	switch strings.ToLower(key) {
	case "value":
		if r.Value != nil {
			return *r.Value, true
		}
	case "duration", "duration_seconds":
		if r.HasEnd && r.End.After(r.Start) {
			return r.End.Sub(r.Start).Seconds(), true
		}
		if r.Duration > 0 {
			return r.Duration, true
		}
	case "hour":
		if !r.Start.IsZero() {
			return float64(r.Start.Hour()) + float64(r.Start.Minute())/60.0 + float64(r.Start.Second())/3600.0, true
		}
	case "day":
		if r.Day >= 1 && r.Day <= 7 {
			return float64(r.Day), true
		}
	}
	if v, ok := recordFieldAny(r, key); ok {
		return numericValue(v)
	}
	return 0, false
}

func recordFieldStrings(r LiveRecord, key string) []string {
	switch strings.ToLower(key) {
	case "stream", "source":
		return []string{r.StreamID}
	case "title":
		if r.Title != "" {
			return []string{r.Title}
		}
	case "text", "body":
		if r.Text != "" {
			return []string{r.Text}
		}
	case "unit":
		if r.Unit != "" {
			return []string{r.Unit}
		}
	}
	v, ok := recordFieldAny(r, key)
	if !ok {
		return nil
	}
	switch x := v.(type) {
	case string:
		return []string{x}
	case []any:
		out := make([]string, 0, len(x))
		for _, item := range x {
			if s, ok := item.(string); ok {
				out = append(out, s)
			} else if n, ok := numericValue(item); ok {
				out = append(out, strconv.FormatFloat(n, 'f', -1, 64))
			}
		}
		return out
	case []string:
		return x
	case bool:
		if x {
			return []string{"true"}
		}
		return []string{"false"}
	default:
		if n, ok := numericValue(x); ok {
			return []string{strconv.FormatFloat(n, 'f', -1, 64)}
		}
	}
	return nil
}

func extractFormulaNumeric(r LiveRecord, sources []string, fieldPath string) (float64, bool) {
	if fieldPath != "" {
		return recordFieldNumber(r, fieldPath)
	}
	// If matched via fallback "stream:fieldName", extract fieldName directly
	if r.SourceKey == r.StreamID {
		for _, src := range sources {
			if idx := strings.IndexByte(src, ':'); idx > 0 && src[:idx] == r.StreamID {
				if v, ok := recordFieldNumber(r, src[idx+1:]); ok {
					return v, true
				}
			}
		}
	}
	if r.Value != nil {
		return *r.Value, true
	}
	if r.HasEnd && r.End.After(r.Start) {
		return math.Round(r.End.Sub(r.Start).Seconds()), true
	}
	if r.Duration > 0 {
		return r.Duration, true
	}
	return 0, false
}

// EvaluateWeekMetrics evaluates all formula metrics in a week against dataset,
// supporting cross-metric references via metric("key") with cycle detection.
func EvaluateWeekMetrics(dataset *WeekDataset, measures map[string]Measure, metrics []Metric) []FormulaMetricResult {
	results := make([]FormulaMetricResult, len(metrics))
	byKey := make(map[string]int, len(metrics))
	parsed := make([]*FormulaExpr, len(metrics))
	for i, m := range metrics {
		byKey[m.Key] = i
		scope := NormalizeScope(m.Scope)
		results[i] = FormulaMetricResult{Key: m.Key, Scope: scope}
		if nonBlank(m.Formula) {
			expr, err := ParseFormula(m.Formula)
			if err != nil {
				results[i].Error = err.Error()
			} else {
				parsed[i] = expr
				results[i].ReferencedSources = ExtractFormulaSources(m.Formula)
			}
		}
	}

	computed := make([]bool, len(metrics))
	visiting := make([]bool, len(metrics))

	var compute func(idx int) error
	compute = func(idx int) error {
		if computed[idx] {
			return nil
		}
		if visiting[idx] {
			return fmt.Errorf("circular metric reference involving %q", metrics[idx].Key)
		}
		visiting[idx] = true
		defer func() {
			visiting[idx] = false
			computed[idx] = true
		}()

		m := metrics[idx]
		scope := NormalizeScope(m.Scope)
		summary := effectiveMetricSummary(m, measures)

		if parsed[idx] == nil {
			// Non-formula metric: expose existing/projected values to other metrics referencing it
			if scope == "weekly" {
				if m.Value != nil {
					v := *m.Value
					results[idx].Value = &v
				} else if len(m.Values) > 0 {
					results[idx].Value = Summarize(m.Values, summary)
				}
			} else {
				vals := make([]*float64, 7)
				copy(vals, m.Values)
				results[idx].Values = vals
				results[idx].Value = Summarize(vals, summary)
			}
			return nil
		}

		var matched []LiveRecord
		ctx := &formulaEvalCtx{
			dataset:         dataset,
			filteredSources: extractFilteredFormulaSources(parsed[idx].root),
			onMatch: func(recs []LiveRecord) {
				matched = append(matched, recs...)
			},
			resolveMetric: func(refKey string, dayIdx int) (*float64, error) {
				targetIdx, ok := byKey[refKey]
				if !ok {
					return nil, nil
				}
				if err := compute(targetIdx); err != nil {
					return nil, err
				}
				if results[targetIdx].Error != "" {
					return nil, fmt.Errorf("referenced metric %q failed: %s", refKey, results[targetIdx].Error)
				}
				if dayIdx >= 0 && dayIdx < len(results[targetIdx].Values) {
					return results[targetIdx].Values[dayIdx], nil
				}
				return results[targetIdx].Value, nil
			},
		}

		if scope == "weekly" {
			val, err := parsed[idx].eval(ctx, -1)
			if err != nil {
				results[idx].Error = err.Error()
				return nil
			}
			results[idx].Value = val
			results[idx].MatchedRecords = matched
			return nil
		}

		vals := make([]*float64, 7)
		for d := 0; d < 7; d++ {
			ctx.steps = 0
			v, err := parsed[idx].eval(ctx, d)
			if err != nil {
				results[idx].Error = err.Error()
				return nil
			}
			vals[d] = v
		}
		results[idx].Values = vals
		results[idx].Value = Summarize(vals, summary)
		results[idx].MatchedRecords = matched
		return nil
	}

	for i := range metrics {
		if results[i].Error != "" {
			continue
		}
		if err := compute(i); err != nil && results[i].Error == "" {
			results[i].Error = err.Error()
		}
	}
	return results
}

func effectiveMetricSummary(m Metric, measures map[string]Measure) string {
	if nonBlank(m.Summary) {
		return strings.ToLower(strings.TrimSpace(m.Summary))
	}
	if def, ok := measures[m.Key]; ok && nonBlank(def.Summary) {
		return strings.ToLower(strings.TrimSpace(def.Summary))
	}
	return "sum"
}
