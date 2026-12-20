package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
	"time"

	"github.com/duycuong/rpg-mmo/shared/constants"
)

// Guard the production construction itself: a coordinator unit test alone
// keeps passing when main stops constructing or attaching it (issue #204).
func TestMainWiresSharedAllocationCoordinator(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var main *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "main" {
			main = fn
		}
	}
	if main == nil {
		t.Fatal("main was not found")
	}
	callArg := func(call *ast.CallExpr, pkg, name, argument string) bool {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok || id.Name != pkg || sel.Sel.Name != name || len(call.Args) == 0 {
			return false
		}
		arg, ok := call.Args[0].(*ast.Ident)
		return ok && arg.Name == argument
	}
	constructed, registryWired, serverWired, flagDefined := false, false, false, false
	ast.Inspect(main.Body, func(node ast.Node) bool {
		if clause, ok := node.(*ast.CaseClause); ok && len(clause.List) == 1 {
			if mode, ok := clause.List[0].(*ast.Ident); ok && mode.Name == "backendRedis" {
				ast.Inspect(clause, func(n ast.Node) bool {
					assignment, ok := n.(*ast.AssignStmt)
					if !ok || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
						return true
					}
					id, ok := assignment.Lhs[0].(*ast.Ident)
					call, isCall := assignment.Rhs[0].(*ast.CallExpr)
					if ok && isCall && id.Name == "allocationCoordinator" && callArg(call, "redisstore", "NewAllocationCoordinatorWithClient", "client") {
						constructed = true
					}
					return true
				})
			}
		}
		if call, ok := node.(*ast.CallExpr); ok {
			registryWired = registryWired || callArg(call, "registry", "WithCoordinator", "allocationCoordinator")
			serverWired = serverWired || callArg(call, "server", "WithAllocationCoordinator", "allocationCoordinator")
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Duration" && len(call.Args) > 1 {
				if raw, ok := call.Args[0].(*ast.BasicLit); ok {
					value, _ := strconv.Unquote(raw.Value)
					if value == "slot-reservation-ttl" {
						flagDefined = true
					}
				}
			}
		}
		return true
	})
	for _, tc := range []struct {
		name  string
		wired bool
	}{
		{"Redis shared-client construction", constructed},
		{"registry attachment", registryWired},
		{"server attachment", serverWired},
		{"reservation TTL flag", flagDefined},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !tc.wired {
				t.Fatal("production allocation coordination wiring is missing")
			}
		})
	}
}

func TestValidateSlotReservationTTL(t *testing.T) {
	for _, tc := range []struct {
		name  string
		ttl   time.Duration
		valid bool
	}{
		{"negative", -time.Second, false}, {"zero", 0, false},
		{"positive", time.Second, true}, {"join token boundary", constants.JoinTokenTTL, true},
		{"above token lifetime", constants.JoinTokenTTL + time.Nanosecond, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateSlotReservationTTL(tc.ttl); (err == nil) != tc.valid {
				t.Fatalf("validate(%s) = %v", tc.ttl, err)
			}
		})
	}
}
