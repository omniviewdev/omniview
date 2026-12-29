package writegate_test

import (
	"go/ast"
	"go/token"
	"go/types"
)

// tooMany is a count that no function may reach: of a send that is made again, or that this cannot follow.
const tooMany = 2

// paths counts the sends that one call of a function can make, along each way through it.
type paths struct {
	info  *types.Info
	sends map[string]map[string]string
}

// sendsOnce says that no way through the function around a send makes more than one. A send in a loop, in a function that can be called again, after a jump, or taken as a value counts as more.
func sendsOnce(one *use, sends map[string]map[string]string) bool {
	if one.fn == nil || one.fn.Body == nil {
		return false
	}
	_, most, _ := paths{info: one.info, sends: sends}.list(one.fn.Body.List)
	return most < tooMany
}

// list answers how many sends were made where the statements are run to their end, the most on any way through them, and whether their end is reached at all.
func (p paths) list(statements []ast.Stmt) (int, int, bool) {
	through, most := 0, 0
	for _, statement := range statements {
		passed, reached, goesOn := p.statement(statement)
		most = max(most, through+reached)
		if !goesOn {
			return through, most, false
		}
		through += passed
	}
	return through, max(most, through), true
}

func (p paths) statement(statement ast.Stmt) (int, int, bool) {
	switch s := statement.(type) {
	case *ast.ReturnStmt:
		return 0, p.in(s), false
	case *ast.BlockStmt:
		return p.list(s.List)
	case *ast.LabeledStmt:
		return p.statement(s.Stmt)
	case *ast.IfStmt:
		ways := [][]ast.Stmt{s.Body.List, nil}
		if s.Else != nil {
			ways[1] = []ast.Stmt{s.Else}
		}
		return p.either(p.in(s.Init)+p.in(s.Cond), ways)
	case *ast.SwitchStmt:
		return p.either(p.in(s.Init)+p.in(s.Tag), clauses(s.Body))
	case *ast.TypeSwitchStmt:
		return p.either(p.in(s.Init)+p.in(s.Assign), clauses(s.Body))
	case *ast.SelectStmt:
		return p.either(0, clauses(s.Body))
	case *ast.ForStmt, *ast.RangeStmt:
		n := p.in(s) * tooMany
		return n, n, true
	case *ast.BranchStmt:
		if s.Tok == token.GOTO || s.Tok == token.FALLTHROUGH || s.Tok == token.BREAK {
			return tooMany, tooMany, true
		}
		return 0, 0, true
	}
	n := p.in(statement)
	return n, n, true
}

// either is one of several ways, after the sends that come before all of them.
func (p paths) either(before int, ways [][]ast.Stmt) (int, int, bool) {
	through, most, goesOn := 0, 0, false
	for _, way := range ways {
		passed, reached, ends := p.list(way)
		most = max(most, reached)
		if ends {
			through, goesOn = max(through, passed), true
		}
	}
	return before + through, before + most, goesOn
}

// clauses are the ways through a switch or a select. What a clause compares or waits for is on its way, and so is that none is taken.
func clauses(body *ast.BlockStmt) [][]ast.Stmt {
	ways := [][]ast.Stmt{nil}
	for _, clause := range body.List {
		switch c := clause.(type) {
		case *ast.CaseClause:
			if c.List == nil {
				ways[0] = c.Body // Its default is where none is taken.
				continue
			}
			way := make([]ast.Stmt, 0, len(c.List)+len(c.Body))
			for _, compared := range c.List {
				way = append(way, &ast.ExprStmt{X: compared})
			}
			ways = append(ways, append(way, c.Body...))
		case *ast.CommClause:
			way := c.Body
			if c.Comm != nil {
				way = append([]ast.Stmt{c.Comm}, way...)
			}
			ways = append(ways, way)
		}
	}
	return ways
}

// in counts the sends that a node names, whatever way it takes through them.
func (p paths) in(node ast.Node) int {
	n := 0
	called := map[ast.Node]bool{}
	if node == nil {
		return 0 // An optional part of a statement that is absent.
	}
	ast.Inspect(node, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			n += tooMany * p.in(node.Body)
			return false
		case *ast.CallExpr:
			called[ast.Unparen(node.Fun)] = true
		case *ast.SelectorExpr:
			method, ok := p.info.Uses[node.Sel].(*types.Func)
			switch {
			case !ok || p.sends[method.Name()] == nil || !takesContext(method) || receiverless(method):
			case called[node]:
				n++
			default:
				n += tooMany
			}
		}
		return true
	})
	return n
}

func receiverless(method *types.Func) bool { return method.Signature().Recv() == nil }
