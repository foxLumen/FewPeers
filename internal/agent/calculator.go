package agent

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Only decimal arithmetic. No variables, functions, statement evaluation or I/O.
var (
	arithmetic        = regexp.MustCompile(`^[0-9+*/(). -]+$`)
	invalidExpression = errors.New("仅可计算有限的十进制四则运算，除数不能为零")
)

func calculate(expression string) (string, error) {
	if len(expression) > 256 || !arithmetic.MatchString(expression) ||
		strings.Contains(expression, "//") || strings.Contains(expression, "/*") {
		return "", invalidExpression
	}
	expr, err := parser.ParseExpr(expression)
	if err != nil {
		return "", invalidExpression
	}
	value, ok := evaluate(expr)
	if !ok || math.IsInf(value, 0) || math.IsNaN(value) {
		return "", invalidExpression
	}
	return strconv.FormatFloat(value, 'g', 12, 64), nil
}

func evaluate(expr ast.Expr) (float64, bool) {
	switch n := expr.(type) {
	case *ast.BasicLit:
		val, err := strconv.ParseFloat(n.Value, 64)
		return val, err == nil
	case *ast.ParenExpr:
		return evaluate(n.X)
	case *ast.UnaryExpr:
		val, ok := evaluate(n.X)
		if n.Op == token.SUB {
			return -val, ok
		}
		return val, ok && n.Op == token.ADD
	case *ast.BinaryExpr:
		a, ok := evaluate(n.X)
		b, valid := evaluate(n.Y)
		if !ok || !valid {
			return 0, false
		}
		switch n.Op {
		case token.ADD:
			return a + b, true
		case token.SUB:
			return a - b, true
		case token.MUL:
			return a * b, true
		case token.QUO:
			if b != 0 {
				return a / b, true
			}
		}
	}
	return 0, false
}
