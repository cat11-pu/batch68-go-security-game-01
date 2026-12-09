package task

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

type tokenKind int

const (
	tokenEOF tokenKind = iota
	tokenIdent
	tokenString
	tokenNumber
	tokenPunct
)

type token struct {
	kind  tokenKind
	text  string
	value Value
	gap   bool
}

type actionParser struct {
	tokens []token
	pos    int
}

type evalState struct {
	ctx      context.Context
	cfg      SandboxConfig
	data     map[string]Value
	caps     map[string]struct{}
	nodes    int
	maxDepth int
	calls    int
	escaped  int
}

type budgetWriter struct {
	builder strings.Builder
	used    int
	limit   int
}

func parseTemplateSource(source string, cfg SandboxConfig, caps map[string]struct{}) (Template, error) {
	if len(source) > cfg.MaxTemplateBytes {
		return Template{}, sandboxFail(ErrInputTooLarge, "template source is %d bytes; limit is %d", len(source), cfg.MaxTemplateBytes)
	}

	segments := make([]Segment, 0)
	totalNodes := 0
	maxDepth := 0
	position := 0

	for position < len(source) {
		relativeOpen := strings.Index(source[position:], "{{")
		if relativeOpen < 0 {
			if position < len(source) {
				segments = append(segments, Segment{Literal: source[position:]})
			}
			break
		}
		open := position + relativeOpen
		if open > position {
			segments = append(segments, Segment{Literal: source[position:open]})
		}

		actionStart := open + 2
		relativeClose := strings.Index(source[actionStart:], "}}")
		if relativeClose < 0 {
			return Template{}, sandboxFail(ErrBadTemplate, "unclosed template action starting at byte %d", open)
		}
		action := source[actionStart : actionStart+relativeClose]
		expression, context, err := parseAction(action)
		if err != nil {
			return Template{}, err
		}
		if err := validateSecurity(expression); err != nil {
			return Template{}, err
		}
		if err := validateCapabilities(expression, caps); err != nil {
			return Template{}, err
		}

		nodeCount := countExpressionNodes(expression)
		depth := expressionDepth(expression)
		if nodeCount > cfg.MaxNodes {
			return Template{}, sandboxFail(ErrNodeBudget, "expression uses %d nodes; per-evaluation limit is %d", nodeCount, cfg.MaxNodes)
		}
		totalNodes += nodeCount
		if totalNodes > cfg.MaxNodes {
			return Template{}, sandboxFail(ErrNodeBudget, "template uses %d expression nodes; per-evaluation limit is %d", totalNodes, cfg.MaxNodes)
		}
		if depth > cfg.MaxDepth {
			return Template{}, sandboxFail(ErrDepthBudget, "expression nesting depth is %d; limit is %d", depth, cfg.MaxDepth)
		}
		if depth > maxDepth {
			maxDepth = depth
		}

		segments = append(segments, Segment{Expr: expression, Context: context})
		position = actionStart + relativeClose + 2
	}

	if strings.TrimSpace(source) == "" {
		return Template{}, sandboxFail(ErrBadTemplate, "template source is empty or contains only whitespace")
	}
	return Template{Source: source, Segments: segments, Nodes: totalNodes, Depth: maxDepth}, nil
}

func parseActionContent(action string, cfg SandboxConfig, caps map[string]struct{}) (Expression, error) {
	expression, _, err := parseAction(action)
	if err != nil {
		return Expression{}, err
	}
	if err := validateSecurity(expression); err != nil {
		return Expression{}, err
	}
	if err := validateCapabilities(expression, caps); err != nil {
		return Expression{}, err
	}
	if countExpressionNodes(expression) > cfg.MaxNodes {
		return Expression{}, sandboxFail(ErrNodeBudget, "expression uses %d nodes; limit is %d", countExpressionNodes(expression), cfg.MaxNodes)
	}
	if expressionDepth(expression) > cfg.MaxDepth {
		return Expression{}, sandboxFail(ErrDepthBudget, "expression nesting depth is %d; limit is %d", expressionDepth(expression), cfg.MaxDepth)
	}
	return expression, nil
}

func parseAction(action string) (Expression, EscapeContext, error) {
	if strings.TrimSpace(action) == "" {
		return Expression{}, EscapeHTML, sandboxFail(ErrBadTemplate, "template action is empty")
	}
	tokens, err := tokenizeAction(action)
	if err != nil {
		return Expression{}, EscapeHTML, err
	}
	parser := &actionParser{tokens: tokens}
	context := EscapeHTML

	if parser.acceptPunct("@") {
		name := parser.next()
		if name.kind != tokenIdent {
			return Expression{}, EscapeHTML, sandboxFail(ErrBadExpression, "expected an escaping context after @")
		}
		context, err = parseEscapeContext(name.text)
		if err != nil {
			return Expression{}, EscapeHTML, err
		}
	} else if current := parser.peek(); current.kind == tokenIdent && strings.EqualFold(current.text, "context") {
		next := parser.tokenAt(parser.pos + 1)
		if next.kind == tokenPunct && next.text == ":" {
			parser.next()
			if err := parser.expectPunct(":"); err != nil {
				return Expression{}, EscapeHTML, err
			}
			name := parser.next()
			if name.kind != tokenIdent {
				return Expression{}, EscapeHTML, sandboxFail(ErrBadExpression, "expected an escaping context after context:")
			}
			context, err = parseEscapeContext(name.text)
			if err != nil {
				return Expression{}, EscapeHTML, err
			}
		} else if contextName, ok := contextFromName(current.text); ok {
			parser.next()
			context = contextName
		}
	} else if current := parser.peek(); current.kind == tokenIdent {
		if contextName, ok := contextFromName(current.text); ok {
			parser.next()
			context = contextName
		}
	}

	expression, err := parser.parsePipe()
	if err != nil {
		return Expression{}, EscapeHTML, err
	}
	if parser.peek().kind != tokenEOF {
		current := parser.peek()
		return Expression{}, EscapeHTML, sandboxFail(ErrBadExpression, "unexpected trailing token %q", tokenDisplay(current))
	}

	if expression.Kind == ExprPipe && expression.Right != nil {
		right := *expression.Right
		if right.Kind == ExprCall && len(right.Args) == 0 {
			if contextName, ok := contextFromName(right.Name); ok {
				context = contextName
				expression = *expression.Left
			}
		}
	}
	return expression, context, nil
}

func tokenizeAction(source string) ([]token, error) {
	tokens := make([]token, 0, len(source)+1)
	gapBefore := false
	for position := 0; position < len(source); {
		current := source[position]
		if isASCIISpace(current) {
			position++
			gapBefore = true
			continue
		}
		start := position
		if isIdentStart(current) {
			for position < len(source) && isIdentPart(source[position]) {
				position++
			}
			text := source[start:position]
			tokens = append(tokens, token{kind: tokenIdent, text: text, gap: gapBefore})
			gapBefore = false
			continue
		}
		if current == '"' || current == '\'' {
			decoded, next, err := scanStringLiteral(source, position, current)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, token{kind: tokenString, text: decoded, value: Value{Kind: ValueString, Str: decoded}, gap: gapBefore})
			position = next
			gapBefore = false
			continue
		}
		if isDigit(current) || (current == '-' && position+1 < len(source) && isDigit(source[position+1])) {
			position++
			for position < len(source) && isDigit(source[position]) {
				position++
			}
			if position+1 < len(source) && source[position] == '.' && isDigit(source[position+1]) {
				position++
				for position < len(source) && isDigit(source[position]) {
					position++
				}
			}
			if position+1 < len(source) && (source[position] == 'e' || source[position] == 'E') {
				exponent := position + 1
				if source[exponent] == '+' || source[exponent] == '-' {
					exponent++
				}
				if exponent < len(source) && isDigit(source[exponent]) {
					position = exponent
					if source[position] == '+' || source[position] == '-' {
						position++
					}
					for position < len(source) && isDigit(source[position]) {
						position++
					}
				}
			}
			raw := source[start:position]
			number, _ := strconv.ParseFloat(raw, 64)
			tokens = append(tokens, token{kind: tokenNumber, text: raw, value: Value{Kind: ValueNumber, Num: number}, gap: gapBefore})
			gapBefore = false
			continue
		}
		if strings.ContainsRune("().[]|,.:@", rune(current)) {
			tokens = append(tokens, token{kind: tokenPunct, text: string(current), gap: gapBefore})
			position++
			gapBefore = false
			continue
		}
		return nil, sandboxFail(ErrBadExpression, "unexpected character %q at byte %d", string(current), start)
	}
	tokens = append(tokens, token{kind: tokenEOF})
	return tokens, nil
}

func scanStringLiteral(source string, start int, quote byte) (string, int, error) {
	var builder strings.Builder
	position := start + 1
	for position < len(source) {
		current := source[position]
		if current == quote {
			return builder.String(), position + 1, nil
		}
		if current == '\\' && position+1 < len(source) {
			escaped := source[position+1]
			switch escaped {
			case 'n':
				builder.WriteByte('\n')
			case 'r':
				builder.WriteByte('\r')
			case 't':
				builder.WriteByte('\t')
			case 'b':
				builder.WriteByte('\b')
			case 'f':
				builder.WriteByte('\f')
			case '\\':
				builder.WriteByte('\\')
			case '"':
				builder.WriteByte('"')
			case '\'':
				builder.WriteByte('\'')
			case 'x':
				if position+3 >= len(source) {
					return "", position, sandboxFail(ErrBadExpression, "invalid hexadecimal string escape")
				}
				value, err := strconv.ParseUint(source[position+2:position+4], 16, 8)
				if err != nil {
					return "", position, sandboxFail(ErrBadExpression, "invalid hexadecimal string escape")
				}
				builder.WriteByte(byte(value))
				position += 4
				continue
			case 'u':
				if position+5 >= len(source) {
					return "", position, sandboxFail(ErrBadExpression, "invalid Unicode string escape")
				}
				value, err := strconv.ParseUint(source[position+2:position+6], 16, 16)
				if err != nil {
					return "", position, sandboxFail(ErrBadExpression, "invalid Unicode string escape")
				}
				builder.WriteRune(rune(value))
				position += 6
				continue
			default:
				builder.WriteByte(escaped)
			}
			position += 2
			continue
		}
		builder.WriteByte(current)
		position++
	}
	return "", position, sandboxFail(ErrBadExpression, "unterminated string literal")
}

func (p *actionParser) peek() token {
	return p.tokenAt(p.pos)
}

func (p *actionParser) tokenAt(index int) token {
	if index >= 0 && index < len(p.tokens) {
		return p.tokens[index]
	}
	return token{kind: tokenEOF}
}

func (p *actionParser) next() token {
	current := p.peek()
	if p.pos < len(p.tokens) {
		p.pos++
	}
	return current
}

func (p *actionParser) acceptPunct(value string) bool {
	current := p.peek()
	if current.kind == tokenPunct && current.text == value {
		p.pos++
		return true
	}
	return false
}

func (p *actionParser) expectPunct(value string) error {
	current := p.peek()
	if current.kind == tokenPunct && current.text == value {
		p.pos++
		return nil
	}
	return sandboxFail(ErrBadExpression, "expected %q but found %s", value, tokenDisplay(current))
}

func (p *actionParser) parsePipe() (Expression, error) {
	left, err := p.parseCallExpression()
	if err != nil {
		return Expression{}, err
	}
	for p.acceptPunct("|") {
		right, err := p.parseCallExpression()
		if err != nil {
			return Expression{}, err
		}
		previous := left
		left = Expression{Kind: ExprPipe, Text: "|", Left: expressionPointer(previous), Right: expressionPointer(right)}
	}
	return left, nil
}

func (p *actionParser) parseCallExpression() (Expression, error) {
	atom, bareIdentifier, err := p.parsePrimaryAtom()
	if err != nil {
		return Expression{}, err
	}
	expression, err := p.parsePostfix(atom)
	if err != nil {
		return Expression{}, err
	}
	if expression.Kind != ExprCall && p.hasSpaceArguments() {
		args := p.parseSpaceArgs()
		if len(args) > 0 {
			if bareIdentifier && expression.Kind == ExprPath && expression.Left == nil && expression.Name != "$" && expression.Text == expression.Name {
				expression = Expression{Kind: ExprCall, Text: expression.Text, Name: callCanonicalName(expression.Name), Args: args}
			} else if expression.Kind == ExprPath {
				receiver := expression.Left
				expression = Expression{Kind: ExprCall, Text: expression.Text, Name: expression.Name, Left: receiver, Args: args}
			}
		}
	}
	if bareIdentifier && expression.Kind == ExprPath && expression.Left == nil && expression.Name != "$" && expression.Text == expression.Name {
		expression = Expression{Kind: ExprCall, Text: expression.Text, Name: callCanonicalName(expression.Name)}
	}
	return expression, nil
}

func (p *actionParser) parsePrimaryAtom() (Expression, bool, error) {
	current := p.peek()
	switch current.kind {
	case tokenEOF:
		return Expression{}, false, sandboxFail(ErrBadExpression, "unexpected end of expression")
	case tokenString:
		p.next()
		return Expression{Kind: ExprLiteral, Text: current.text, literal: current.value}, false, nil
	case tokenNumber:
		p.next()
		return Expression{Kind: ExprLiteral, Text: current.text, literal: current.value}, false, nil
	case tokenIdent:
		p.next()
		switch strings.ToLower(current.text) {
		case "true":
			return Expression{Kind: ExprLiteral, Text: current.text, literal: Value{Kind: ValueBool, Bool: true}}, false, nil
		case "false":
			return Expression{Kind: ExprLiteral, Text: current.text, literal: Value{Kind: ValueBool, Bool: false}}, false, nil
		case "null", "nil":
			return Expression{Kind: ExprLiteral, Text: current.text, literal: Value{Kind: ValueNull}}, false, nil
		}
		return Expression{Kind: ExprPath, Text: current.text, Name: current.text}, true, nil
	case tokenPunct:
		switch current.text {
		case ".":
			p.next()
			name := p.next()
			if name.kind != tokenIdent {
				return Expression{}, false, sandboxFail(ErrBadExpression, "expected path segment after '.'")
			}
			return Expression{Kind: ExprPath, Text: "." + name.text, Name: name.text}, false, nil
		case "(":
			p.next()
			inner, err := p.parsePipe()
			if err != nil {
				return Expression{}, false, err
			}
			if err := p.expectPunct(")"); err != nil {
				return Expression{}, false, err
			}
			return inner, false, nil
		default:
			return Expression{}, false, sandboxFail(ErrBadExpression, "unexpected token %s", tokenDisplay(current))
		}
	default:
		return Expression{}, false, sandboxFail(ErrBadExpression, "unexpected token %s", tokenDisplay(current))
	}
}

func (p *actionParser) parsePostfix(expression Expression) (Expression, error) {
	for {
		current := p.peek()
		if current.kind == tokenPunct && current.text == "." && !current.gap {
			p.next()
			name := p.next()
			if name.kind != tokenIdent {
				return Expression{}, sandboxFail(ErrBadExpression, "expected property name after '.'")
			}
			previous := expression
			expression = Expression{Kind: ExprPath, Text: name.text, Name: name.text, Left: expressionPointer(previous)}
			continue
		}
		if current.kind == tokenPunct && current.text == "[" {
			p.next()
			index, err := p.parsePipe()
			if err != nil {
				return Expression{}, err
			}
			if err := p.expectPunct("]"); err != nil {
				return Expression{}, err
			}
			previous := expression
			expression = Expression{Kind: ExprIndex, Text: "index", Left: expressionPointer(previous), Right: expressionPointer(index)}
			continue
		}
		if current.kind == tokenPunct && current.text == "(" {
			p.next()
			args, err := p.parseParenthesizedArgs()
			if err != nil {
				return Expression{}, err
			}
			if expression.Kind == ExprPath && expression.Left == nil && expression.Name != "$" && expression.Text == expression.Name {
				expression = Expression{Kind: ExprCall, Text: expression.Text, Name: callCanonicalName(expression.Name), Args: args}
			} else {
				previous := expression
				expression = Expression{Kind: ExprCall, Text: expression.Text, Name: expression.Name, Left: expressionPointer(previous), Args: args}
			}
			continue
		}
		break
	}
	return expression, nil
}

func (p *actionParser) parseParenthesizedArgs() ([]Expression, error) {
	args := make([]Expression, 0)
	if p.acceptPunct(")") {
		return args, nil
	}
	for {
		arg, err := p.parsePipe()
		if err != nil {
			return nil, err
		}
		args = append(args, arg)
		if p.acceptPunct(",") {
			if p.acceptPunct(")") {
				return args, nil
			}
			continue
		}
		if err := p.expectPunct(")"); err != nil {
			return nil, err
		}
		return args, nil
	}
}

func (p *actionParser) hasSpaceArguments() bool {
	return argumentStarter(p.peek())
}

func (p *actionParser) parseSpaceArgs() []Expression {
	args := make([]Expression, 0)
	for argumentStarter(p.peek()) {
		arg, err := p.parseCallExpression()
		if err != nil {
			break
		}
		args = append(args, arg)
		p.acceptPunct(",")
	}
	return args
}

func argumentStarter(current token) bool {
	switch current.kind {
	case tokenIdent, tokenString, tokenNumber:
		return true
	case tokenPunct:
		return current.text == "(" || (current.text == "." && current.gap)
	default:
		return false
	}
}

func expressionPointer(expression Expression) *Expression {
	copy := expression
	return &copy
}

func tokenDisplay(current token) string {
	if current.kind == tokenEOF {
		return "end of expression"
	}
	if current.text == "" {
		return string(rune(current.kind))
	}
	return fmt.Sprintf("%q", current.text)
}

func isASCIISpace(value byte) bool {
	return value == ' ' || value == '\t' || value == '\n' || value == '\r' || value == '\v' || value == '\f'
}

func isIdentStart(value byte) bool {
	return value == '_' || value == '$' || (value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z')
}

func isIdentPart(value byte) bool {
	return isIdentStart(value) || isDigit(value)
}

func isDigit(value byte) bool {
	return value >= '0' && value <= '9'
}

func canonicalCapabilityName(raw string) (string, bool) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" || len(name) > 64 {
		return "", false
	}
	for index := 0; index < len(name); index++ {
		value := name[index]
		if index == 0 {
			if !(value >= 'a' && value <= 'z') {
				return "", false
			}
			continue
		}
		if !(value >= 'a' && value <= 'z') && !isDigit(value) && value != '_' {
			return "", false
		}
	}
	return name, true
}

func callCanonicalName(raw string) string {
	name, ok := canonicalCapabilityName(raw)
	if !ok {
		return strings.ToLower(strings.TrimSpace(raw))
	}
	return name
}

func parseEscapeContext(raw string) (EscapeContext, error) {
	key := strings.ToLower(strings.TrimSpace(raw))
	key = strings.ReplaceAll(key, "_", "-")
	key = strings.ReplaceAll(key, " ", "-")
	switch key {
	case "html", "html-text":
		return EscapeHTML, nil
	case "attr", "attribute", "html-attr":
		return EscapeAttr, nil
	case "js", "javascript", "js-string":
		return EscapeJS, nil
	case "url", "uri", "url-path", "url-query":
		return EscapeURL, nil
	case "text", "plain", "raw-text":
		return EscapeText, nil
	default:
		return EscapeHTML, sandboxFail(ErrBadContext, "unknown escaping context %q", raw)
	}
}

func contextFromName(raw string) (EscapeContext, bool) {
	context, err := parseEscapeContext(raw)
	return context, err == nil
}

var dangerousIdentifiers = map[string]struct{}{
	"reflect": {}, "valueof": {}, "gettype": {}, "type": {}, "typeof": {},
	"getmethod": {}, "method": {}, "call": {}, "invoke": {}, "forname": {},
	"class": {}, "mro": {}, "classloader": {}, "loadclass": {}, "runtime": {},
	"exec": {}, "eval": {}, "compile": {}, "system": {}, "popen": {}, "cmd": {},
	"command": {}, "shell": {}, "process": {}, "os": {}, "env": {}, "file": {},
	"open": {}, "read": {}, "write": {}, "import": {}, "template": {}, "include": {},
	"printf": {}, "__class__": {}, "__mro__": {}, "__dict__": {}, "__globals__": {},
	"__builtins__": {}, "__import__": {}, "__bases__": {}, "__subclasses__": {},
	"__init__": {}, "__call__": {}, "__getattr__": {}, "__setattr__": {},
	"__delattr__": {}, "__reduce__": {}, "__reduce_ex__": {}, "getfield": {},
	"setfield": {}, "getdeclaredmethod": {}, "newinstance": {}, "loadlibrary": {},
	"unsafe": {}, "pointer": {}, "goroutine": {}, "func": {}, "function": {},
	"interface": {},
}

var dangerousSubstrings = []string{
	"reflect", "method", "invoke", "class", "exec", "eval", "import",
	"runtime", "process", "system", "command", "shell", "popen", "forname",
	"getfield", "setfield",
}

func dangerousIdentifier(name string) bool {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "$" {
		return false
	}
	if strings.Contains(key, "__") {
		return true
	}
	if _, dangerous := dangerousIdentifiers[key]; dangerous {
		return true
	}
	for _, fragment := range dangerousSubstrings {
		if strings.Contains(key, fragment) {
			return true
		}
	}
	return false
}

func validateSecurity(expression Expression) error {
	switch expression.Kind {
	case ExprLiteral:
		return nil
	case ExprPath:
		if dangerousIdentifier(expression.Name) {
			return sandboxFail(ErrEscapeAttempt, "reflection or method traversal segment %q is forbidden", expression.Name)
		}
		if expression.Left != nil {
			return validateSecurity(*expression.Left)
		}
	case ExprCall:
		if expression.Left != nil {
			return sandboxFail(ErrEscapeAttempt, "method or receiver call %s crosses the evaluation boundary", describeExpression(expression))
		}
		if dangerousIdentifier(expression.Name) {
			return sandboxFail(ErrEscapeAttempt, "forbidden reflection or escape capability %q", expression.Name)
		}
		for index := range expression.Args {
			if err := validateSecurity(expression.Args[index]); err != nil {
				return err
			}
		}
	case ExprIndex:
		if err := validateSecurity(*expression.Left); err != nil {
			return err
		}
		if err := validateSecurity(*expression.Right); err != nil {
			return err
		}
		if expression.Right.Kind == ExprLiteral && expression.Right.literal.Kind == ValueString && dangerousIdentifier(expression.Right.literal.Str) {
			return sandboxFail(ErrEscapeAttempt, "reflection or method index key %q is forbidden", expression.Right.literal.Str)
		}
	case ExprPipe:
		if err := validateSecurity(*expression.Left); err != nil {
			return err
		}
		if err := validateSecurity(*expression.Right); err != nil {
			return err
		}
	}
	return nil
}

func validateCapabilities(expression Expression, caps map[string]struct{}) error {
	switch expression.Kind {
	case ExprCall:
		if expression.Left == nil {
			name := callCanonicalName(expression.Name)
			if _, allowed := caps[name]; !allowed {
				return sandboxFail(ErrCapabilityDenied, "capability %q is not registered in the allowlist", expression.Name)
			}
		}
		for index := range expression.Args {
			if err := validateCapabilities(expression.Args[index], caps); err != nil {
				return err
			}
		}
	case ExprPath:
		if expression.Left != nil {
			return validateCapabilities(*expression.Left, caps)
		}
	case ExprIndex:
		if err := validateCapabilities(*expression.Left, caps); err != nil {
			return err
		}
		if err := validateCapabilities(*expression.Right, caps); err != nil {
			return err
		}
	case ExprPipe:
		if err := validateCapabilities(*expression.Left, caps); err != nil {
			return err
		}
		if err := validateCapabilities(*expression.Right, caps); err != nil {
			return err
		}
	}
	return nil
}

func countExpressionNodes(expression Expression) int {
	count := 1
	if expression.Left != nil {
		count += countExpressionNodes(*expression.Left)
	}
	if expression.Right != nil {
		count += countExpressionNodes(*expression.Right)
	}
	for index := range expression.Args {
		count += countExpressionNodes(expression.Args[index])
	}
	return count
}

func expressionDepth(expression Expression) int {
	switch expression.Kind {
	case ExprCall, ExprPipe, ExprIndex:
		depth := 1
		if expression.Left != nil {
			depth = max(depth, expressionDepth(*expression.Left)+1)
		}
		if expression.Right != nil {
			depth = max(depth, expressionDepth(*expression.Right)+1)
		}
		for index := range expression.Args {
			depth = max(depth, expressionDepth(expression.Args[index])+1)
		}
		return depth
	default:
		return 0
	}
}

func describeExpression(expression Expression) string {
	switch expression.Kind {
	case ExprCall:
		if expression.Left != nil {
			return expression.Text + "(" + strconv.Itoa(len(expression.Args)) + " args)"
		}
		return expression.Name + "(...)"
	case ExprPath:
		return expression.Text
	default:
		return expression.Kind.String()
	}
}

func (kind ExprKind) String() string {
	switch kind {
	case ExprLiteral:
		return "literal"
	case ExprPath:
		return "path"
	case ExprCall:
		return "call"
	case ExprPipe:
		return "pipe"
	case ExprIndex:
		return "index"
	default:
		return "unknown"
	}
}

func executeTemplate(ctx context.Context, tmpl Template, data map[string]Value, cfg SandboxConfig, caps map[string]struct{}) (evaluationReport, error) {
	state := &evalState{ctx: ctx, cfg: cfg, data: data, caps: caps}
	writer := &budgetWriter{limit: cfg.MaxOutputBytes}

	for index := range tmpl.Segments {
		segment := tmpl.Segments[index]
		if err := state.checkContext(); err != nil {
			return state.report(writer), err
		}
		if segment.Literal != "" {
			if err := writer.writeString(segment.Literal); err != nil {
				return state.report(writer), err
			}
			continue
		}
		value, err := state.evaluate(segment.Expr, 0)
		if err != nil {
			return state.report(writer), err
		}
		text, err := valueToText(value)
		if err != nil {
			return state.report(writer), err
		}
		encoded := escapeForContext(text, segment.Context)
		if err := writer.writeString(encoded); err != nil {
			return state.report(writer), err
		}
		state.escaped++
	}
	return state.report(writer), nil
}

func (state *evalState) report(writer *budgetWriter) evaluationReport {
	return evaluationReport{
		output: writer.builder.String(),
		counters: evaluationCounters{
			Nodes:           state.nodes,
			Depth:           state.maxDepth,
			CapabilityCalls: state.calls,
			EscapedValues:   state.escaped,
			OutputBytes:     writer.used,
		},
	}
}

func (state *evalState) checkContext() error {
	if state.ctx == nil {
		return nil
	}
	if err := state.ctx.Err(); err != nil {
		return mapContextError(err)
	}
	return nil
}

func mapContextError(err error) error {
	switch {
	case errors.Is(err, context.Canceled):
		return sandboxFail(ErrCanceled, "evaluation stopped because context was canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return sandboxFail(ErrTimeout, "evaluation exceeded the configured deadline")
	default:
		return sandboxFail(ErrCanceled, "evaluation context ended: %v", err)
	}
}

func (writer *budgetWriter) writeString(value string) error {
	length := len(value)
	if writer.used+length > writer.limit {
		return sandboxFail(ErrOutputBudget, "output would reach %d bytes; limit is %d", writer.used+length, writer.limit)
	}
	writer.builder.WriteString(value)
	writer.used += length
	return nil
}

func (state *evalState) visitNode() error {
	state.nodes++
	if state.nodes > state.cfg.MaxNodes {
		return sandboxFail(ErrNodeBudget, "visited node %d exceeds per-evaluation limit %d", state.nodes, state.cfg.MaxNodes)
	}
	return nil
}

func (state *evalState) enterDepth(parentDepth int) (int, error) {
	depth := parentDepth + 1
	if depth > state.cfg.MaxDepth {
		return depth, sandboxFail(ErrDepthBudget, "nesting depth %d exceeds limit %d", depth, state.cfg.MaxDepth)
	}
	if depth > state.maxDepth {
		state.maxDepth = depth
	}
	return depth, nil
}

func (state *evalState) evaluate(expression Expression, parentDepth int) (Value, error) {
	if err := state.checkContext(); err != nil {
		return Value{}, err
	}
	if err := state.visitNode(); err != nil {
		return Value{}, err
	}
	switch expression.Kind {
	case ExprLiteral:
		return expression.literal, nil
	case ExprPath:
		return state.evaluatePath(expression, parentDepth)
	case ExprIndex:
		return state.evaluateIndex(expression, parentDepth)
	case ExprCall:
		return state.evaluateCallBody(expression, parentDepth, nil)
	case ExprPipe:
		return state.evaluatePipe(expression, parentDepth)
	default:
		return Value{}, sandboxFail(ErrBadExpression, "unsupported expression kind %d", expression.Kind)
	}
}

func (state *evalState) evaluatePath(expression Expression, parentDepth int) (Value, error) {
	if expression.Left != nil {
		left := *expression.Left
		if left.Kind == ExprPath && left.Name == "$" && left.Left == nil {
			return state.lookupRoot(expression.Name)
		}
		base, err := state.evaluate(left, parentDepth)
		if err != nil {
			return Value{}, err
		}
		return accessPathField(base, expression.Name)
	}
	if expression.Name == "$" {
		return Value{Kind: ValueNull}, nil
	}
	return state.lookupRoot(expression.Name)
}

func (state *evalState) lookupRoot(name string) (Value, error) {
	value, exists := state.data[name]
	if !exists {
		return Value{}, sandboxFail(ErrUnknownValue, "path %s is not resolvable in sandbox data", name)
	}
	return value, nil
}

func accessPathField(value Value, name string) (Value, error) {
	return Value{}, sandboxFail(ErrUnknownValue, "field %q is not available on %s value", name, valueKindName(value.Kind))
}

func valueKindName(kind ValueKind) string {
	switch kind {
	case ValueNull:
		return "null"
	case ValueString:
		return "string"
	case ValueNumber:
		return "number"
	case ValueBool:
		return "bool"
	case ValueList:
		return "list"
	default:
		return "unknown"
	}
}

func (state *evalState) evaluateIndex(expression Expression, parentDepth int) (Value, error) {
	depth, err := state.enterDepth(parentDepth)
	if err != nil {
		return Value{}, err
	}
	base, err := state.evaluate(*expression.Left, depth)
	if err != nil {
		return Value{}, err
	}
	indexValue, err := state.evaluate(*expression.Right, depth)
	if err != nil {
		return Value{}, err
	}
	if base.Kind == ValueList {
		index, valid := integerIndex(indexValue)
		if !valid || index < 0 || index >= len(base.List) {
			return Value{}, sandboxFail(ErrOutOfRange, "index %s is out of range for list length %d", indexDisplay(indexValue), len(base.List))
		}
		return base.List[index], nil
	}
	if base.Kind == ValueString {
		index, valid := integerIndex(indexValue)
		if !valid || index < 0 || index >= len(base.Str) {
			return Value{}, sandboxFail(ErrOutOfRange, "index %s is out of range for string length %d", indexDisplay(indexValue), len(base.Str))
		}
		return Value{Kind: ValueString, Str: string(base.Str[index])}, nil
	}
	return Value{}, sandboxFail(ErrOutOfRange, "index operation requires a list or string, got %s", valueKindName(base.Kind))
}

func integerIndex(value Value) (int, bool) {
	if value.Kind != ValueNumber || math.IsNaN(value.Num) || math.IsInf(value.Num, 0) || value.Num != math.Trunc(value.Num) {
		return 0, false
	}
	index := int(value.Num)
	if float64(index) != value.Num {
		return 0, false
	}
	return index, true
}

func indexDisplay(value Value) string {
	text, err := valueToText(value)
	if err != nil {
		return "invalid"
	}
	return text
}

func (state *evalState) evaluatePipe(expression Expression, parentDepth int) (Value, error) {
	depth, err := state.enterDepth(parentDepth)
	if err != nil {
		return Value{}, err
	}
	left, err := state.evaluate(*expression.Left, depth)
	if err != nil {
		return Value{}, err
	}
	if expression.Right == nil {
		return Value{}, sandboxFail(ErrBadExpression, "pipe has no right expression")
	}
	if expression.Right.Kind == ExprCall {
		if err := state.visitNode(); err != nil {
			return Value{}, err
		}
		return state.evaluateCallBody(*expression.Right, depth, &left)
	}
	return state.evaluate(*expression.Right, depth)
}

func (state *evalState) evaluateCallBody(expression Expression, parentDepth int, implicit *Value) (Value, error) {
	depth, err := state.enterDepth(parentDepth)
	if err != nil {
		return Value{}, err
	}
	if err := state.checkContext(); err != nil {
		return Value{}, err
	}
	if expression.Left != nil {
		return Value{}, sandboxFail(ErrEscapeAttempt, "method or receiver call is not executable in the sandbox")
	}
	name := callCanonicalName(expression.Name)
	if _, allowed := state.caps[name]; !allowed {
		return Value{}, sandboxFail(ErrCapabilityDenied, "capability %q is not registered in the allowlist", expression.Name)
	}

	args := make([]Value, 0, len(expression.Args)+1)
	if implicit != nil {
		args = append(args, *implicit)
	}
	for index := range expression.Args {
		arg, err := state.evaluate(expression.Args[index], depth)
		if err != nil {
			return Value{}, err
		}
		args = append(args, arg)
	}
	state.calls++
	return invokeCapability(state.ctx, name, args)
}

func invokeCapability(ctx context.Context, name string, args []Value) (Value, error) {
	if err := ctx.Err(); err != nil {
		return Value{}, mapContextError(err)
	}
	switch name {
	case "upper":
		text, err := requiredStringArg(args, 0, name)
		if err != nil {
			return Value{}, err
		}
		return Value{Kind: ValueString, Str: strings.ToUpper(text)}, nil
	case "lower":
		text, err := requiredStringArg(args, 0, name)
		if err != nil {
			return Value{}, err
		}
		return Value{Kind: ValueString, Str: strings.ToLower(text)}, nil
	case "trim":
		text, err := requiredStringArg(args, 0, name)
		if err != nil {
			return Value{}, err
		}
		return Value{Kind: ValueString, Str: strings.TrimSpace(text)}, nil
	case "len":
		if len(args) != 1 {
			return Value{}, sandboxFail(ErrBadExpression, "len requires exactly one argument")
		}
		switch args[0].Kind {
		case ValueString:
			return Value{Kind: ValueNumber, Num: float64(len(args[0].Str))}, nil
		case ValueList:
			return Value{Kind: ValueNumber, Num: float64(len(args[0].List))}, nil
		default:
			return Value{}, sandboxFail(ErrBadExpression, "len requires a string or list argument")
		}
	case "join":
		if len(args) < 1 || len(args) > 2 {
			return Value{}, sandboxFail(ErrBadExpression, "join requires a list and optional separator")
		}
		if args[0].Kind != ValueList {
			return Value{}, sandboxFail(ErrBadExpression, "join requires a list argument")
		}
		separator := ","
		if len(args) == 2 {
			if args[1].Kind != ValueString {
				return Value{}, sandboxFail(ErrBadExpression, "join separator must be a string")
			}
			separator = args[1].Str
		}
		parts := make([]string, len(args[0].List))
		for index, item := range args[0].List {
			if index&1023 == 0 {
				if err := ctx.Err(); err != nil {
					return Value{}, mapContextError(err)
				}
			}
			text, err := valueToText(item)
			if err != nil {
				return Value{}, err
			}
			parts[index] = text
		}
		return Value{Kind: ValueString, Str: strings.Join(parts, separator)}, nil
	default:
		return Value{}, sandboxFail(ErrCapabilityDenied, "capability %q has no registered safe implementation", name)
	}
}

func requiredStringArg(args []Value, index int, capability string) (string, error) {
	if index >= len(args) {
		return "", sandboxFail(ErrBadExpression, "%s requires a string argument", capability)
	}
	if args[index].Kind != ValueString {
		return "", sandboxFail(ErrBadExpression, "%s requires a string argument", capability)
	}
	return args[index].Str, nil
}

func valueToText(value Value) (string, error) {
	switch value.Kind {
	case ValueString:
		return value.Str, nil
	case ValueNumber:
		return formatNumber(value.Num), nil
	case ValueBool:
		return strconv.FormatBool(value.Bool), nil
	case ValueNull:
		return "", nil
	case ValueList:
		parts := make([]string, 0, len(value.List))
		for _, item := range value.List {
			text, err := valueToText(item)
			if err != nil {
				return "", err
			}
			parts = append(parts, text)
		}
		return "[" + strings.Join(parts, " ") + "]", nil
	default:
		return "", sandboxFail(ErrBadExpression, "cannot render value kind %d", value.Kind)
	}
}

func formatNumber(number float64) string {
	if math.IsNaN(number) {
		return "NaN"
	}
	if math.IsInf(number, 0) {
		if number > 0 {
			return "+Inf"
		}
		return "-Inf"
	}
	if number == math.Trunc(number) && number >= -1e18 && number <= 1e18 {
		return strconv.FormatInt(int64(number), 10)
	}
	return strconv.FormatFloat(number, 'f', -1, 64)
}

func escapeForContext(text string, context EscapeContext) string {
	var builder strings.Builder
	for _, runeValue := range text {
		switch context {
		case EscapeHTML, EscapeAttr:
			switch runeValue {
			case '&':
				builder.WriteString("&amp;")
			case '<':
				builder.WriteString("&lt;")
			case '>':
				builder.WriteString("&gt;")
			case '"':
				builder.WriteString("&#34;")
			case '\'':
				builder.WriteString("&#39;")
			default:
				builder.WriteRune(runeValue)
			}
		case EscapeJS:
			switch runeValue {
			case '\\':
				builder.WriteString(`\\`)
			case '"':
				builder.WriteString(`\"`)
			case '\'':
				builder.WriteString(`\'`)
			case '\n':
				builder.WriteString(`\n`)
			case '\r':
				builder.WriteString(`\r`)
			case '\t':
				builder.WriteString(`\t`)
			case '\b':
				builder.WriteString(`\b`)
			case '\f':
				builder.WriteString(`\f`)
			case '<':
				builder.WriteString(`\u003c`)
			case '>':
				builder.WriteString(`\u003e`)
			case '&':
				builder.WriteString(`\u0026`)
			case '\u2028':
				builder.WriteString(`\u2028`)
			case '\u2029':
				builder.WriteString(`\u2029`)
			default:
				if runeValue < 0x20 || runeValue == 0x7f {
					builder.WriteString(fmt.Sprintf(`\u%04x`, runeValue))
				} else {
					builder.WriteRune(runeValue)
				}
			}
		case EscapeURL:
			for _, byteValue := range []byte(string(runeValue)) {
				if isURLUnreserved(byteValue) {
					builder.WriteByte(byteValue)
				} else {
					builder.WriteString(fmt.Sprintf("%%%02X", byteValue))
				}
			}
		case EscapeText:
			builder.WriteRune(runeValue)
		default:
			builder.WriteRune(runeValue)
		}
	}
	return builder.String()
}

func isURLUnreserved(value byte) bool {
	return isDigit(value) || (value >= 'a' && value <= 'z') || (value >= 'A' && value <= 'Z') || value == '-' || value == '.' || value == '_' || value == '~'
}
