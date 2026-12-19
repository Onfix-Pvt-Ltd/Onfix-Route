package code

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"strconv"
	"strings"
)

const (
	maxReplyBytes = 4096
	maxExprBytes  = 1024
	maxExprNodes  = 128
	// Bounds on every evaluated integer make arithmetic predictably safe:
	// even a product of two permitted integers fits in int64.
	integerLimit int64 = 1000000000
)

var (
	errReply   = errors.New("expected a JSON object with a single replacement string")
	errSyntax  = errors.New("replacement is not a valid Go return expression")
	errSubset  = errors.New("replacement exceeds the supported expression subset")
	errCompute = errors.New("replacement has undefined or out-of-range arithmetic")
	errGrade   = errors.New("hidden functional test failed")
)

type value struct {
	integer int64
	boolean bool
	isBool  bool
}

func (d definition) grade(reply string) error {
	replacement, err := readReplacement(reply)
	if err != nil {
		return err
	}
	expression, err := applyEdit(d, replacement)
	if err != nil {
		return err
	}
	for _, test := range d.tests {
		params := make(map[string]int64, len(d.parameters))
		for i, parameter := range d.parameters {
			params[parameter] = test.input[i]
		}
		got, err := evaluate(expression, params)
		if err != nil {
			return err
		}
		if got != test.want {
			return errGrade
		}
	}
	return nil
}

// ValidateEdit applies the proposed edit to the fixture's virtual file and
// checks its expression and type without evaluating the hidden tests.
func ValidateEdit(id, reply string) error {
	replacement, err := readReplacement(reply)
	if err != nil {
		return err
	}
	for i, d := range definitions {
		// Use the same public fixture IDs as Tasks and Source.
		if id == fmt.Sprintf("code-%02d", i+1) {
			_, err := applyEdit(d, replacement)
			return err
		}
	}
	return errors.New("unknown code fixture")
}

// readReplacement accepts exactly the documented response shape. In particular,
// duplicate keys and trailing documents cannot hide an alternate edit.
func readReplacement(reply string) (string, error) {
	if len(reply) > maxReplyBytes {
		return "", errReply
	}
	decoder := json.NewDecoder(strings.NewReader(reply))
	open, err := decoder.Token()
	if err != nil || open != json.Delim('{') {
		return "", errReply
	}
	key, err := decoder.Token()
	if err != nil || key != "replacement" {
		return "", errReply
	}
	var expression string
	if err := decoder.Decode(&expression); err != nil || len(expression) > maxExprBytes || strings.TrimSpace(expression) == "" {
		return "", errReply
	}
	close, err := decoder.Token()
	if err != nil || close != json.Delim('}') {
		return "", errReply
	}
	if _, err := decoder.Token(); err != io.EOF {
		return "", errReply
	}
	return expression, nil
}

// applyEdit parses an expression independently, verifies its syntax tree, applies
// the formatted expression to the virtual source, and type-checks that source.
// No model output is written to disk, compiled, or run as executable code.
func applyEdit(d definition, replacement string) (ast.Expr, error) {
	expression, err := parser.ParseExpr(replacement)
	if err != nil {
		return nil, errSyntax
	}
	if !allowedExpression(expression, d.parameters) {
		return nil, errSubset
	}

	var formatted bytes.Buffer
	if err := format.Node(&formatted, token.NewFileSet(), expression); err != nil {
		return nil, errSyntax
	}
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, d.path, d.source(formatted.String()), 0)
	if err != nil {
		return nil, errSyntax
	}
	// There are no imports in the generated file, and no importer is configured.
	conf := types.Config{}
	if _, err := conf.Check(d.packageName, files, []*ast.File{file}, nil); err != nil {
		return nil, errSyntax
	}
	fn, ok := file.Decls[0].(*ast.FuncDecl)
	if !ok || fn.Body == nil || len(fn.Body.List) != 1 {
		return nil, errSyntax
	}
	ret, ok := fn.Body.List[0].(*ast.ReturnStmt)
	if !ok || len(ret.Results) != 1 {
		return nil, errSyntax
	}
	return ret.Results[0], nil
}

func allowedExpression(expression ast.Expr, parameters []string) bool {
	names := make(map[string]bool, len(parameters)+2)
	names["true"], names["false"] = true, true
	for _, name := range parameters {
		names[name] = true
	}
	count := 0
	valid := true
	ast.Inspect(expression, func(node ast.Node) bool {
		if node == nil || !valid {
			return false
		}
		count++
		if count > maxExprNodes {
			valid = false
			return false
		}
		switch n := node.(type) {
		case *ast.ParenExpr:
		case *ast.Ident:
			valid = names[n.Name]
		case *ast.BasicLit:
			// ParseInt with base zero uses Go's integer literal prefixes.
			integer, err := strconv.ParseInt(n.Value, 0, 64)
			valid = n.Kind == token.INT && err == nil && integer >= 0 && integer <= integerLimit
		case *ast.UnaryExpr:
			switch n.Op {
			case token.ADD, token.SUB, token.NOT:
			default:
				valid = false
			}
		case *ast.BinaryExpr:
			switch n.Op {
			case token.ADD, token.SUB, token.MUL, token.QUO, token.REM,
				token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ,
				token.LAND, token.LOR:
			default:
				valid = false
			}
		default:
			valid = false
		}
		return valid
	})
	return valid
}

func integerValue(integer int64) (value, error) {
	if integer > integerLimit || integer < -integerLimit {
		return value{}, errCompute
	}
	return value{integer: integer}, nil
}

func booleanValue(boolean bool) (value, error) {
	return value{boolean: boolean, isBool: true}, nil
}

// evaluate interprets only the allowlisted AST of a successfully type-checked
// expression. The evaluator preserves Go integer division and short-circuiting.
func evaluate(expression ast.Expr, params map[string]int64) (value, error) {
	switch n := expression.(type) {
	case *ast.ParenExpr:
		return evaluate(n.X, params)
	case *ast.Ident:
		if n.Name == "true" || n.Name == "false" {
			return booleanValue(n.Name == "true")
		}
		i, ok := params[n.Name]
		if !ok {
			return value{}, errSubset
		}
		return integerValue(i)
	case *ast.BasicLit:
		i, err := strconv.ParseInt(n.Value, 0, 64)
		if err != nil {
			return value{}, errSubset
		}
		return integerValue(i)
	case *ast.UnaryExpr:
		arg, err := evaluate(n.X, params)
		if err != nil {
			return value{}, err
		}
		switch n.Op {
		case token.ADD:
			return arg, nil
		case token.SUB:
			return integerValue(-arg.integer)
		case token.NOT:
			return booleanValue(!arg.boolean)
		}
	case *ast.BinaryExpr:
		left, err := evaluate(n.X, params)
		if err != nil {
			return value{}, err
		}
		// Avoid evaluating unreachable divisions and other expressions.
		if (n.Op == token.LAND && !left.boolean) || (n.Op == token.LOR && left.boolean) {
			return left, nil
		}
		right, err := evaluate(n.Y, params)
		if err != nil {
			return value{}, err
		}
		return evaluateBinary(n.Op, left, right)
	}
	return value{}, errSubset
}

func evaluateBinary(op token.Token, left, right value) (value, error) {
	switch op {
	case token.EQL:
		return booleanValue(left == right)
	case token.NEQ:
		return booleanValue(left != right)
	case token.LAND:
		return booleanValue(left.boolean && right.boolean)
	case token.LOR:
		return booleanValue(left.boolean || right.boolean)
	}

	a, b := left.integer, right.integer
	switch op {
	case token.ADD:
		return integerValue(a + b)
	case token.SUB:
		return integerValue(a - b)
	case token.MUL:
		return integerValue(a * b)
	case token.QUO:
		if b == 0 {
			return value{}, errCompute
		}
		return integerValue(a / b)
	case token.REM:
		if b == 0 {
			return value{}, errCompute
		}
		return integerValue(a % b)
	case token.LSS:
		return booleanValue(a < b)
	case token.LEQ:
		return booleanValue(a <= b)
	case token.GTR:
		return booleanValue(a > b)
	case token.GEQ:
		return booleanValue(a >= b)
	}
	return value{}, errSubset
}
