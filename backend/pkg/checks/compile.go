package checks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"cel.dev/cel-go/cel"
	celast "cel.dev/cel-go/common/ast"
	"cel.dev/cel-go/common/operators"
	"cel.dev/cel-go/common/types"
	"cel.dev/cel-go/common/types/ref"

	"github.com/omniviewdev/omniview/backend/pkg/resourcecatalog/celtypes"
	"github.com/omniviewdev/plugin-sdk/pkg/celprofile"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// The names of the variables of the check predicate profile, and of the two
// object types that the checker knows them by.
const (
	selfVar     = "self"
	paramsVar   = "params"
	nowVar      = "now"
	factsField  = "facts"
	bodyField   = "body"
	selfType    = "omniview.check.Self"
	paramsType  = "omniview.check.Params"
	resourceVar = "resource" // the variable of the schema environment that holds the body
)

// compiled is a loaded check: its data, what it reads, and the programs it has
// compiled so far. Everything but the programs is fixed when the check loads, so
// any number of workers may share it.
type compiled struct {
	data check.Check
	// owner is the first element of the id: the plugin that ships the check, or
	// user. It is the plugin of the fingerprint of a finding.
	owner string
	// major is the major version of the check, the number whose change gives
	// every finding of it a new fingerprint.
	major int
	// step is Check.Clock, and zero for a check that does not read the time.
	step      time.Duration
	needsBody bool
	params    *paramSet
	// evidence holds the evidence expressions, ordered by name.
	evidence []evidenceSource
	// template is the parsed message.
	template []templatePart
	// reads holds every fact that any expression reads, ordered by name.
	reads []factSpec
	// anchors are the tests of facts that the predicate of a check that judges the subject whole cannot pass without.
	anchors []anchor

	mu       sync.Mutex
	programs map[string]programEntry
}

type evidenceSource struct {
	name       string
	expression string
}

// programEntry is the result of compiling a check for one schema environment,
// kept so that a check that does not compile is not compiled again for every
// subject.
type programEntry struct {
	program *program
	errors  []LoadError
}

// program is the compiled form of a check for one schema environment: the
// CEL programs of its expressions.
type program struct {
	*compiled
	// in and key are the programs of Each.In and of the key of an element, and nil
	// for a check that judges the subject whole.
	in  cel.Program
	key cel.Program
	// when is the predicate.
	when     cel.Program
	evidence []evidenceProgram
	segments []segment
	// static says the message has no placeholder, and segments holds the one text.
	static bool
}

type evidenceProgram struct {
	name string
	prog cel.Program
}

// segment is a piece of the message: literal text, the value of one evidence
// item, or the value of a path that a program reads.
type segment struct {
	// text is the literal text, or the source of the path of a quoted program.
	text string
	// evidence is the index of the evidence item that fills the placeholder, or -1.
	evidence int
	prog     cel.Program
}

// contentKey names the programs that a check compiles for an environment. A check
// that does not read the body does not depend on the environment at all.
func (c *compiled) contentKey(env *celtypes.Environment) string {
	if !c.needsBody || env == nil {
		return ""
	}
	return env.ContentKey
}

// programFor returns the programs of the check for the schema environment of its
// subject's type, compiling them the first time. env is nil for a type without a
// schema, which reads the body as dyn. Programs are cached by the content key of
// the environment, so one program serves every subject of a schema revision.
func (c *compiled) programFor(env *celtypes.Environment) (*program, []LoadError) {
	key := c.contentKey(env)
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry, ok := c.programs[key]; ok {
		return entry.program, entry.errors
	}
	entry := c.compile(env)
	if c.programs == nil {
		c.programs = make(map[string]programEntry, 1)
	}
	c.programs[key] = entry
	return entry.program, entry.errors
}

// release forgets the programs of one schema revision, so that a revision the
// catalog has retired does not stay in memory.
func (c *compiled) release(contentKey string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.programs, contentKey)
}

// failf adds an error of one field of the check.
func (c *compiled) failf(errs *[]LoadError, field, format string, args ...any) {
	*errs = append(*errs, LoadError{Check: c.data.ID, Field: field, Message: fmt.Sprintf(format, args...)})
}

// compile builds the programs of the check against one schema environment, and
// reports every expression that does not compile.
func (c *compiled) compile(schema *celtypes.Environment) programEntry {
	var errs []LoadError
	env, err := c.environment(schema)
	if err != nil {
		c.failf(&errs, "env", "%v", err)
		return programEntry{program: nil, errors: errs}
	}
	p := &program{
		compiled: c, in: nil, key: nil, when: nil, evidence: nil, segments: nil, static: false,
	}
	if each := c.data.Each; each != nil {
		env = c.compileEach(p, env, each, &errs)
		if env == nil {
			return programEntry{program: nil, errors: errs}
		}
	}
	var whenType *types.Type
	p.when, whenType = c.expression(env, "when", c.data.When, &errs)
	if whenType != nil && whenType.Kind() != types.BoolKind && whenType.Kind() != types.DynKind {
		c.failf(&errs, "when", "the predicate must give true or false, and gives %s", whenType)
	}
	p.evidence = make([]evidenceProgram, 0, len(c.evidence))
	for _, source := range c.evidence {
		prog, _ := c.expression(env, "evidence."+source.name, source.expression, &errs)
		p.evidence = append(p.evidence, evidenceProgram{name: source.name, prog: prog})
	}
	p.segments, p.static = c.compileMessage(env, &errs)
	if len(errs) > 0 {
		return programEntry{program: nil, errors: errs}
	}
	return programEntry{program: p, errors: nil}
}

// compileEach compiles the list and the key of Each, and returns the environment
// in which the other expressions run: the one that also declares the variable of
// the element. It returns nil when the list does not compile, because then the
// type of the element is not known and the rest would only repeat the error.
func (c *compiled) compileEach(p *program, env *cel.Env, each *check.Each, errs *[]LoadError) *cel.Env {
	in, listType := c.expression(env, "each.in", each.In, errs)
	if listType == nil {
		return nil
	}
	element := types.DynType
	switch {
	case listType.Kind() == types.ListKind && len(listType.Parameters()) == 1:
		element = listType.Parameters()[0]
	case listType.Kind() != types.DynKind:
		c.failf(errs, "each.in", "the list of each must give a list, and gives %s", listType)
		return nil
	}
	p.in = in
	inner, err := env.Extend(cel.Variable(each.As, element))
	if err != nil {
		c.failf(errs, "each.as", "%v", err)
		return nil
	}
	var keyType *types.Type
	p.key, keyType = c.expression(inner, "each.key", each.KeyExpression(), errs)
	if keyType != nil && keyType.Kind() != types.StringKind && keyType.Kind() != types.DynKind {
		c.failf(errs, "each.key", "the key of an element must give text, and gives %s", keyType)
	}
	return inner
}

// compileMessage compiles the placeholders of the message that read the subject
// or the element of Each.
func (c *compiled) compileMessage(env *cel.Env, errs *[]LoadError) ([]segment, bool) {
	if len(c.template) == 1 && c.template[0].path == "" && c.template[0].evidence == "" {
		return []segment{{text: c.template[0].literal, evidence: -1, prog: nil}}, true
	}
	segments := make([]segment, 0, len(c.template))
	for _, part := range c.template {
		switch {
		case part.path != "":
			prog, _ := c.expression(env, "message", part.path, errs)
			segments = append(segments, segment{text: part.path, evidence: -1, prog: prog})
		case part.evidence != "":
			index := slices.IndexFunc(c.evidence, func(e evidenceSource) bool { return e.name == part.evidence })
			segments = append(segments, segment{text: "", evidence: index, prog: nil})
		default:
			segments = append(segments, segment{text: part.literal, evidence: -1, prog: nil})
		}
	}
	return segments, false
}

// expression compiles one expression: it parses it, applies the gates of the
// profile, type-checks it against env and builds its program. It returns the
// program and the type of the result, or records the first problem under field
// and returns nils.
func (c *compiled) expression(env *cel.Env, field, source string, errs *[]LoadError) (cel.Program, *types.Type) {
	ast, problem := c.parse(env, source)
	if problem != "" {
		c.failf(errs, field, "%s", problem)
		return nil, nil
	}
	checked, issues := env.Check(ast)
	if issues.Err() != nil {
		c.failf(errs, field, "%s", firstIssue(issues))
		return nil, nil
	}
	if err := celprofile.AdmitRegex(checked); err != nil {
		c.failf(errs, field, "%v", err)
		return nil, nil
	}
	options, err := celprofile.ProgramOptions()
	if err != nil {
		c.failf(errs, field, "%v", err)
		return nil, nil
	}
	prog, err := env.Program(checked, options...)
	if err != nil {
		c.failf(errs, field, "the expression cannot be run: %v", err)
		return nil, nil
	}
	return prog, checked.OutputType()
}

// parse reads an expression and applies the profile's gates that come before the
// type check. It returns the text of the first problem, or an empty one.
func (c *compiled) parse(env *cel.Env, source string) (*cel.Ast, string) {
	if source == "" {
		return nil, "the expression is empty"
	}
	if len(source) > celprofile.MaxSourceBytes {
		return nil, fmt.Sprintf("the expression is longer than %d bytes", celprofile.MaxSourceBytes)
	}
	ast, issues := env.Parse(source)
	if issues.Err() != nil {
		return nil, firstIssue(issues)
	}
	if err := celprofile.Admit(ast, c.reserved); err != nil {
		return nil, err.Error()
	}
	return ast, ""
}

// reserved says which names a macro variable of an expression may not take: the
// variables of the profile, and the variable of the element of Each.
func (c *compiled) reserved(name string) bool {
	return name == selfVar || name == paramsVar || name == nowVar ||
		(c.data.Each != nil && name == c.data.Each.As)
}

// firstIssue is the text of the first problem that parsing or checking found.
func firstIssue(issues *cel.Issues) string {
	if errs := issues.Errors(); len(errs) > 0 {
		return errs[0].Message
	}
	return issues.Err().Error()
}

// environment builds the checking environment of the check against one schema
// environment: the profile's parser plus the variables self, params and, for a
// check that sets Clock, now.
func (c *compiled) environment(schema *celtypes.Environment) (*cel.Env, error) {
	parser, err := celprofile.Parser()
	if err != nil {
		return nil, err
	}
	inner := parser.CELTypeProvider()
	body := types.DynType
	if c.needsBody && schema != nil {
		probe, probeErr := parser.Extend(schema.Options...)
		if probeErr != nil {
			return nil, probeErr
		}
		inner = probe.CELTypeProvider()
		body = variableType(probe, resourceVar)
	}
	self := map[string]*types.Type{factsField: types.NewMapType(types.StringType, types.DynType)}
	if c.needsBody {
		self[bodyField] = body
	}
	options := []cel.EnvOption{
		cel.CustomTypeProvider(newShapes(inner, map[string]map[string]*types.Type{
			selfType:   self,
			paramsType: c.params.fields,
		})),
		cel.Variable(selfVar, cel.ObjectType(selfType)),
		cel.Variable(paramsVar, cel.ObjectType(paramsType)),
	}
	if c.step > 0 {
		options = append(options, cel.Variable(nowVar, cel.TimestampType))
	}
	return parser.Extend(options...)
}

// variableType is the type that env declares for a variable.
func variableType(env *cel.Env, name string) *types.Type {
	for _, declared := range env.Variables() {
		if declared.Name() == name {
			return declared.Type()
		}
	}
	return types.DynType
}

// shapes is the type provider of a check's environment. It adds the object types
// of self and params, which only the checker knows, to the provider of the schema
// environment, which it asks for every other type. At run time self and params
// are plain maps, as the values of a schema are, so no accessor is declared.
type shapes struct {
	inner   types.Provider
	structs map[string]map[string]*types.Type
}

var _ types.Provider = (*shapes)(nil)

func newShapes(inner types.Provider, structs map[string]map[string]*types.Type) *shapes {
	return &shapes{inner: inner, structs: structs}
}

// EnumValue implements types.Provider.
func (s *shapes) EnumValue(enumName string) ref.Val { return s.inner.EnumValue(enumName) }

// FindIdent implements types.Provider.
func (s *shapes) FindIdent(identName string) (ref.Val, bool) { return s.inner.FindIdent(identName) }

// FindStructType implements types.Provider.
func (s *shapes) FindStructType(structType string) (*types.Type, bool) {
	if _, ok := s.structs[structType]; ok {
		return types.NewTypeTypeWithParam(types.NewObjectType(structType)), true
	}
	return s.inner.FindStructType(structType)
}

// FindStructFieldNames implements types.Provider.
func (s *shapes) FindStructFieldNames(structType string) ([]string, bool) {
	fields, ok := s.structs[structType]
	if !ok {
		return s.inner.FindStructFieldNames(structType)
	}
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, true
}

// FindStructFieldType implements types.Provider.
func (s *shapes) FindStructFieldType(structType, fieldName string) (*types.FieldType, bool) {
	fields, ok := s.structs[structType]
	if !ok {
		return s.inner.FindStructFieldType(structType, fieldName)
	}
	fieldType, found := fields[fieldName]
	if !found {
		return nil, false
	}
	return &types.FieldType{Type: fieldType, IsSet: nil, GetFrom: nil, IsJSONField: false}, true
}

// NewValue implements types.Provider. The object types of self and params are
// for checking only and cannot be built in an expression.
func (s *shapes) NewValue(structType string, fields map[string]ref.Val) ref.Val {
	if _, ok := s.structs[structType]; ok {
		return types.NewErr("%s cannot be constructed", structType)
	}
	return s.inner.NewValue(structType, fields)
}

// templatePart is one piece of a parsed message: literal text, the value of one
// evidence item, or the value of a path that reads the subject or the element of
// Each. Exactly one of the three is set, except for an empty message, which is one
// empty literal.
type templatePart struct {
	literal  string
	evidence string
	path     string
}

// evidencePathLen is the length of the path of an evidence placeholder: evidence
// and the name of the value.
const evidencePathLen = 2

func noPart() templatePart { return templatePart{literal: "", evidence: "", path: ""} }

// parseTemplate reads a message: text with {evidence.name} placeholders, and
// {self.facts.name} and {<each variable>.path} placeholders that read the subject
// or the element. {{ and }} stand for the braces. It returns the first problem
// as text. A placeholder that names no evidence value, or reads something other
// than evidence, self or the variable of Each, is a problem.
func parseTemplate(message string, evidence []evidenceSource, as string) ([]templatePart, string) {
	var parts []templatePart
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			parts = append(parts, templatePart{literal: text.String(), evidence: "", path: ""})
			text.Reset()
		}
	}
	for i := 0; i < len(message); i++ {
		switch c := message[i]; {
		case c == '{' && i+1 < len(message) && message[i+1] == '{':
			text.WriteByte('{')
			i++
		case c == '}' && i+1 < len(message) && message[i+1] == '}':
			text.WriteByte('}')
			i++
		case c == '}':
			return nil, "a } has no { before it: write }} for a brace"
		case c == '{':
			end := strings.IndexByte(message[i:], '}')
			if end < 0 {
				return nil, "a placeholder is not closed: write {{ for a brace"
			}
			part, problem := placeholder(message[i+1:i+end], evidence, as)
			if problem != "" {
				return nil, problem
			}
			flush()
			parts = append(parts, part)
			i += end
		default:
			text.WriteByte(c)
		}
	}
	flush()
	switch {
	case len(parts) == 0:
		parts = append(parts, templatePart{literal: "", evidence: "", path: ""})
	case len(parts) == 1 && parts[0].literal != "":
		parts[0].literal = clip(parts[0].literal)
	}
	return parts, ""
}

// placeholder reads the path between the braces of one placeholder.
func placeholder(path string, evidence []evidenceSource, as string) (templatePart, string) {
	names := strings.Split(path, ".")
	if slices.ContainsFunc(names, func(name string) bool { return !identifier(name) }) {
		return noPart(), fmt.Sprintf("the placeholder {%s} is not a path of names separated by dots", path)
	}
	root := names[0]
	switch {
	case root == "evidence":
		if len(names) != evidencePathLen {
			return noPart(), "an evidence placeholder names one value, as {evidence.name}"
		}
		if !slices.ContainsFunc(evidence, func(e evidenceSource) bool { return e.name == names[1] }) {
			return noPart(), fmt.Sprintf("the check has no evidence value named %q", names[1])
		}
		return templatePart{literal: "", evidence: names[1], path: ""}, ""
	case root == selfVar || (as != "" && root == as):
		return templatePart{literal: "", evidence: "", path: path}, ""
	default:
		return noPart(), fmt.Sprintf("the placeholder {%s} reads evidence, self or the variable of each", path)
	}
}

// identifier reports whether s is a plain name: letters, digits and underscores,
// not starting with a digit.
func identifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

// factRead is one read of self.facts by a literal name. It is optional when the
// expression tests the fact for presence, with has() or with the in operator:
// that is how a check says it handles a fact that is absent.
type factRead struct {
	name     string
	optional bool
}

// analysis is what an expression reads of self.
type analysis struct {
	reads    []factRead
	usesBody bool
}

// binaryOperands is the count of operands of the operators that read self.facts:
// the index and the in operator.
const binaryOperands = 2

const (
	problemComputed = "self.facts is read by a name that is not a literal: name the fact in the expression, as self.facts.name or self.facts[\"name\"]"
	problemBare     = "self.facts may only be read by name, as self.facts.name or self.facts[\"name\"], so that the facts the check reads are known before it runs"
)

// analyze finds what a parsed expression reads of self: the facts it reads by
// name, and whether it reads the body. It returns the text of the first problem,
// which is a read of self.facts that is not by a literal name.
func analyze(ast *cel.Ast) (analysis, string) {
	root := ast.NativeRep().Expr()
	var result analysis
	// The self.facts nodes of the expression, each marked when it has been read by
	// name. One that is not marked at the end is read some other way.
	facts := map[int64]bool{}
	celast.PreOrderVisit(root, celast.NewExprVisitor(func(expr celast.Expr) {
		if expr.Kind() != celast.SelectKind {
			return
		}
		selected := expr.AsSelect()
		if operand := selected.Operand(); operand.Kind() == celast.IdentKind && operand.AsIdent() == selfVar {
			switch selected.FieldName() {
			case factsField:
				facts[expr.ID()] = false
			case bodyField:
				result.usesBody = true
			}
		}
	}))
	if len(facts) == 0 {
		return result, ""
	}
	problem := ""
	celast.PreOrderVisit(root, celast.NewExprVisitor(func(expr celast.Expr) {
		if expr.Kind() == celast.SelectKind {
			selected := expr.AsSelect()
			if _, ok := facts[selected.Operand().ID()]; ok {
				facts[selected.Operand().ID()] = true
				result.reads = append(result.reads, factRead{name: selected.FieldName(), optional: selected.IsTestOnly()})
			}
		}
		if expr.Kind() == celast.CallKind {
			problem = cmp.Or(problem, readByCall(expr.AsCall(), facts, &result))
		}
	}))
	for _, read := range facts {
		if !read {
			problem = cmp.Or(problem, problemBare)
		}
	}
	return result, problem
}

// readByCall records a read of self.facts that is an index or a presence test
// with the in operator, and returns the problem that a name which is not literal
// makes.
func readByCall(call celast.CallExpr, facts map[int64]bool, result *analysis) string {
	args := call.Args()
	if len(args) != binaryOperands {
		return ""
	}
	var operand, key celast.Expr
	optional := false
	switch call.FunctionName() {
	case operators.Index:
		operand, key = args[0], args[1]
	case operators.In:
		operand, key, optional = args[1], args[0], true
	default:
		return ""
	}
	if _, ok := facts[operand.ID()]; !ok {
		return ""
	}
	facts[operand.ID()] = true
	if key.Kind() == celast.LiteralKind {
		if name, ok := key.AsLiteral().(types.String); ok {
			result.reads = append(result.reads, factRead{name: string(name), optional: optional})
			return ""
		}
	}
	return problemComputed
}
