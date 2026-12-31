package repolayout

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// moduleRules hold a package together whose one large type, the root, is being split into modules (row S3 of docs/codebase/violations.md).
// Each rule is a method that answers what breaks it. It covers this one directory: who holds or takes the root in another package is not seen.
// Names are read, not types, so neither is an assertion that takes the place of another in a function that is listed, what a function does
// that a module is given, a type switch in a function that is no method of a module, or a generic function that casts, called in a method that
// is there already. A mutex that is locked through a pointer or a sync.Locker is not seen either.
type moduleRules struct {
	dir string
	// roots are the type that joins the modules, and the interfaces that stand for all of it.
	roots []string
	// modules stand in the order in which they may name each other: each only those before it.
	modules []moduleSize
	// anyAllowed are the types that may hold a value of any type, because it comes from outside the host and cannot be the root,
	// and how many each holds.
	anyAllowed map[string]int
	// interfaces are the methods of each interface that a module can reach.
	interfaces map[string]int
	// assertions are the type assertions that the methods of a module make, by method.
	assertions map[string]int
	// holders are the types that name the root, and takers the functions with a parameter or a result of it.
	holders, takers []string
	// casts is how many type assertions the package makes to a type that leads to the root.
	casts int
	// writeLocks are the modules whose methods alone lock a mutex to write, by the name of the mutex. A write without the lock is not seen.
	writeLocks map[string]string
}

// moduleSize is how many methods and fields a module has. A number that goes up gets a comment beside it with the reason and the pull request.
type moduleSize struct {
	name            string
	methods, fields int
}

func TestModulesAreClosed(t *testing.T) {
	for _, rules := range []moduleRules{pluginModules(), resourceModules()} {
		for _, fault := range rules.faults(readPackage(t, filepath.Join("..", "..", rules.dir))) {
			t.Errorf("%s: %s", rules.dir, fault)
		}
	}
	if t.Failed() {
		t.Log("The root is the large type that is being split into modules (row S3 of docs/codebase/violations.md). " +
			"Each rule is a method of moduleRules in modules_test.go; the lists and numbers are in modules_plugin_test.go and modules_resource_test.go. " +
			"Raise a number only with the reason in a comment beside it.")
	}
}

// Each source compiles in the package and gives a module, or a new type, the root. Each has to be caught for its own reason.
func TestModulesAreClosedCatchesEachWayRound(t *testing.T) {
	rules := resourceModules()
	pkg := readPackage(t, filepath.Join("..", "..", rules.dir))
	var wide strings.Builder
	for i := range 586 {
		fmt.Fprintf(&wide, "m%d(); ", i)
	}
	for name, tried := range map[string]struct{ source, want string }{
		"a field that leads to the root": {
			"type connectionBook struct{ sources *sourceCoordinator }",
			"connectionBook reaches the root: connectionBook -> sourceCoordinator -> controller",
		},
		"a module that stands after it": {
			"type generations struct{ book *connectionBook }",
			"generations reaches connectionBook, which stands after it: generations -> connectionBook. Give it a function or an interface",
		},
		"an interface with most of the root": {
			"type everything interface{ " + wide.String() + "}; type connectionBook struct{ all everything }",
			"interface everything, which a module can reach, has 586 methods, its entry says 0. List it if it has only what the module uses",
		},
		"an interface that takes in the root's": {
			"type everything interface{ Service }; type connectionBook struct{ all everything }",
			"interface everything, which a module can reach",
		},

		"an interface without a name, one type away": {
			"type connectionLooks struct{ all interface{ ServiceShutdown() error } }",
			"connectionLooks has an interface without a name or without a method, which could hold the root: name what it is used for, or list the type in anyAllowed",
		},
		"a field of any type, one type away": {
			"type connectionLooks struct{ all any }",
			"connectionLooks has an interface without a name or without a method, which could hold the root: name what it is used for, or list the type in anyAllowed",
		},
		"a second field of any type, where one is allowed": {
			"type lastKnownEntry struct{ value, all any }",
			"lastKnownEntry holds 2 values of any type, its entry in anyAllowed says 1",
		},
		"an assertion of what is behind an interface": {
			"func (b *connectionBook) tried() { _ = b.history().(*GraphIngest).ctrl }",
			"connectionBook.tried makes 1 type assertions, its entry says 0. Add the method that it needs to the interface",
		},
		"an interface without a method": {
			"type everything interface{}; type connectionLooks struct{ all everything }",
			"everything has an interface without a name or without a method, which could hold the root",
		},
		"a type switch on it": {
			"func (b *connectionBook) tried() { switch b.history().(type) {} }",
			"connectionBook.tried makes 1 type assertions",
		},
		"an assertion in a function": {
			"func tried(h connectionHistory) { _ = h.(*GraphIngest).ctrl }",
			fmt.Sprintf("the package makes %d type assertions to a type that leads to the root", rules.casts+1),
		},
		"a package variable of the root": {
			"var tried *controller",
			"package variable tried leads to the root",
		},
		"a package variable of what holds the root": {
			"var tried = &sourceCoordinator{}",
			"package variable tried leads to the root",
		},

		"a type that holds the root as an interface": {
			"type tried struct{ c Controller }",
			"tried holds the root and is not listed: give it a module, or an interface of what it uses",
		},
		"a function that answers the root as an interface": {
			"func tried() Service { return nil }",
			"tried takes or answers the root and is not listed: give it a module, or an interface of what it uses",
		},
		"a function that takes the root under another name": {
			"type hub = *controller; type other = hub; func tried(c other) {}",
			"tried takes or answers the root",
		},
		"a write of what a module guards": {
			"func (c *controller) tried() { c.connectionBook.connsMu.Lock() }",
			"controller.tried locks connsMu for writing, which only methods of connectionBook may do. Add a method there that makes the whole write, and call it",
		},
		"a method more": {
			"func (b *connectionBook) tried() {}",
			"A cast through unsafe, reflect or a generic also shows here",
		},
	} {
		t.Run(name, func(t *testing.T) {
			faults := rules.faults(pkg.with(t, "package resource\n"+tried.source))
			if !slices.ContainsFunc(faults, func(fault string) bool { return strings.Contains(fault, tried.want) }) {
				t.Errorf("not caught: want %q, got %q", tried.want, faults)
			}
		})
	}
}

// A list that is longer than what is there would let the next one in unseen.
func TestModulesAreClosedCatchesAnEntryForNothing(t *testing.T) {
	rules := resourceModules()
	rules.holders, rules.takers = append(rules.holders, "gone"), append(rules.takers, "gone")
	rules.interfaces["connectionHistory"]++
	rules.anyAllowed["gone"] = 1
	faults := rules.faults(readPackage(t, filepath.Join("..", "..", rules.dir)))
	want := []string{
		"gone holds 0 values of any type, its entry in anyAllowed says 1. Count only what comes from outside the host",
		"interface connectionHistory, which a module can reach, has 2 methods, its entry says 3. List it if it has only what the module uses",
		"gone no longer holds the root: take it off the list",
		"gone no longer takes or answers the root: take it off the list",
	}
	if !slices.Equal(faults, want) {
		t.Errorf("got %q, want %q", faults, want)
	}
}

func (rules moduleRules) faults(pkg sourcePackage) []string {
	return slices.Concat(
		rules.reachFaults(pkg), rules.orderFaults(pkg), rules.interfaceFaults(pkg), rules.assertionFaults(pkg),
		rules.variableFaults(pkg), rules.takerFaults(pkg), rules.sizeFaults(pkg), rules.writeFaults(pkg),
	)
}

// reachFaults: no module leads to the root, through fields, function types and interfaces, in however many steps.
func (rules moduleRules) reachFaults(pkg sourcePackage) []string {
	var faults []string
	for _, module := range rules.modules {
		if len(pkg.types[module.name]) == 0 {
			faults = append(faults, module.name+" was not found")
		}
		if way := pkg.wayTo(rules.roots, module.name); way != nil {
			faults = append(faults, fmt.Sprintf("%s reaches the root: %s. Give it an interface of what it uses",
				module.name, strings.Join(way, " -> ")))
		}
	}
	return faults
}

// orderFaults: a module leads only to those that stand before it.
func (rules moduleRules) orderFaults(pkg sourcePackage) []string {
	var faults []string
	for i, module := range rules.modules {
		for _, later := range rules.modules[i+1:] {
			if way := pkg.wayTo([]string{later.name}, module.name); way != nil {
				faults = append(faults, fmt.Sprintf("%s reaches %s, which stands after it: %s. Give it a function or an interface",
					module.name, later.name, strings.Join(way, " -> ")))
			}
		}
	}
	return faults
}

// interfaceFaults: what a module can reach behind an interface has a name, is small, and is listed.
// An interface with most of the root's methods would be the root under another name.
func (rules moduleRules) interfaceFaults(pkg sourcePackage) []string {
	var faults []string
	reached, methods := map[string]bool{}, map[string]int{}
	for _, module := range rules.modules {
		pkg.addReachable(module.name, reached)
	}
	for _, name := range slices.Sorted(maps.Keys(reached)) {
		for _, declared := range pkg.types[name] {
			_, is := declared.(*ast.InterfaceType)
			if is {
				methods[name] = pkg.methodsOf(name, map[string]bool{})
			}
			_, allowed := rules.anyAllowed[name]
			if is && methods[name] == 0 || !is && !allowed && anyValues(declared) > 0 {
				faults = append(faults, name+" has an interface without a name or without a method, which could hold the root: name what it is used for, "+
					"or list the type in anyAllowed if the value comes from outside the host")
			}
		}
	}
	held := map[string]int{}
	for name := range rules.anyAllowed {
		for _, declared := range pkg.types[name] {
			held[name] = max(held[name], anyValues(declared))
		}
	}
	faults = append(faults, changedCounts(
		"%s holds %d values of any type, its entry in anyAllowed says %d. Count only what comes from outside the host", held, rules.anyAllowed)...)
	return append(faults, changedCounts(
		"interface %s, which a module can reach, has %d methods, its entry says %d. List it if it has only what the module uses", methods, rules.interfaces)...)
}

// assertionFaults: a module does not look behind an interface, and every assertion that can lead to the root is counted.
func (rules moduleRules) assertionFaults(pkg sourcePackage) []string {
	made, casts := map[string]int{}, 0
	for _, fn := range pkg.functions {
		ofModule := slices.ContainsFunc(rules.modules, func(module moduleSize) bool { return module.name == receiverOf(fn) })
		ast.Inspect(fn, func(node ast.Node) bool {
			assertion, is := node.(*ast.TypeAssertExpr)
			if is && ofModule {
				made[nameOf(fn)]++
			}
			if is && assertion.Type != nil && slices.ContainsFunc(typeNames(assertion.Type), rules.leadsToRoot(pkg)) {
				casts++
			}
			return true
		})
	}
	faults := changedCounts("%s makes %d type assertions, its entry says %d. Add the method that it needs to the interface", made, rules.assertions)
	if casts != rules.casts {
		faults = append(faults, fmt.Sprintf("the package makes %d type assertions to a type that leads to the root, its entry says %d", casts, rules.casts))
	}
	return faults
}

// variableFaults: no variable of the package leads to the root, by its type, by its value or by the function that makes it.
func (rules moduleRules) variableFaults(pkg sourcePackage) []string {
	var faults []string
	for _, spec := range pkg.variables {
		var names []string
		if spec.Type != nil {
			names = typeNames(spec.Type)
		}
		for _, value := range spec.Values {
			names = append(names, pkg.madeBy(value)...)
		}
		for _, variable := range spec.Names {
			if variable.Name != "_" && slices.ContainsFunc(names, rules.leadsToRoot(pkg)) {
				faults = append(faults, fmt.Sprintf("package variable %s leads to the root", variable.Name))
			}
		}
	}
	return faults
}

// takerFaults: who holds the root, and who is given it, only get fewer.
func (rules moduleRules) takerFaults(pkg sourcePackage) []string {
	roots := pkg.withAliases(rules.roots)
	isRoot := func(name string) bool { return slices.Contains(roots, name) }
	var holders, takers []string
	for name, named := range pkg.names {
		if !isRoot(name) && slices.ContainsFunc(named, isRoot) {
			holders = append(holders, name)
		}
	}
	for _, fn := range pkg.functions {
		if slices.ContainsFunc(typeNames(fn.Type), isRoot) {
			takers = append(takers, nameOf(fn))
		}
	}
	slices.Sort(holders)
	slices.Sort(takers)
	return slices.Concat(changedNames("holds", holders, rules.holders), changedNames("takes or answers", takers, rules.takers))
}

// changedNames says which names are not on the list, and which are on it for nothing.
func changedNames(does string, have, listed []string) []string {
	var faults []string
	for _, name := range have {
		if !slices.Contains(listed, name) {
			faults = append(faults, fmt.Sprintf("%s %s the root and is not listed: give it a module, or an interface of what it uses", name, does))
		}
	}
	for _, name := range listed {
		if !slices.Contains(have, name) {
			faults = append(faults, fmt.Sprintf("%s no longer %s the root: take it off the list", name, does))
		}
	}
	return faults
}

// sizeFaults: a module does not grow unseen. What it has more, the root has too, because it embeds the module.
func (rules moduleRules) sizeFaults(pkg sourcePackage) []string {
	var faults []string
	for _, module := range rules.modules {
		methods, fields := pkg.sizeOf(module.name)
		if methods != module.methods || fields != module.fields {
			faults = append(faults, fmt.Sprintf("%s has %d methods and %d fields, its entry says %d and %d. A cast through unsafe, reflect or a generic also shows here",
				module.name, methods, fields, module.methods, module.fields))
		}
	}
	return faults
}

// writeFaults: what a module guards is written by its own methods.
func (rules moduleRules) writeFaults(pkg sourcePackage) []string {
	var faults []string
	for _, fn := range pkg.functions {
		ast.Inspect(fn, func(node ast.Node) bool {
			lock, is := node.(*ast.SelectorExpr)
			if !is || lock.Sel.Name != "Lock" && lock.Sel.Name != "TryLock" {
				return true
			}
			mutex, _ := lock.X.(*ast.SelectorExpr)
			if mutex == nil {
				return true
			}
			if owner := rules.writeLocks[mutex.Sel.Name]; owner != "" && owner != receiverOf(fn) {
				faults = append(faults, fmt.Sprintf("%s locks %s for writing, which only methods of %s may do. Add a method there that makes the whole write, and call it",
					nameOf(fn), mutex.Sel.Name, owner))
			}
			return true
		})
	}
	return faults
}

func (rules moduleRules) leadsToRoot(pkg sourcePackage) func(name string) bool {
	return func(name string) bool { return pkg.wayTo(rules.roots, name) != nil }
}

// changedCounts says where have and want differ. message is given the name and both numbers.
func changedCounts(message string, have, want map[string]int) []string {
	names := slices.AppendSeq(slices.Collect(maps.Keys(have)), maps.Keys(want))
	slices.Sort(names)
	var faults []string
	for _, name := range slices.Compact(names) {
		if have[name] != want[name] {
			faults = append(faults, fmt.Sprintf(message, name, have[name], want[name]))
		}
	}
	return faults
}

// sourcePackage is what the files of a directory declare that are no tests, under every build tag and system.
type sourcePackage struct {
	// types are the declarations of each type: more than one where files for two systems declare it.
	types map[string][]ast.Expr
	// names are the types that the declarations of a type name.
	names     map[string][]string
	functions []*ast.FuncDecl
	variables []*ast.ValueSpec
}

func readPackage(t *testing.T, dir string) sourcePackage {
	t.Helper()
	pkg := sourcePackage{types: map[string][]ast.Expr{}, names: map[string][]string{}, functions: nil, variables: nil}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".go") && !strings.HasSuffix(entry.Name(), "_test.go") {
			pkg.add(t, filepath.Join(dir, entry.Name()), nil)
		}
	}
	return pkg
}

// with is the package with one more file. It leaves pkg as it is.
func (pkg sourcePackage) with(t *testing.T, source string) sourcePackage {
	t.Helper()
	pkg.types, pkg.names = maps.Clone(pkg.types), maps.Clone(pkg.names)
	pkg.add(t, "tried.go", source)
	return pkg
}

func (pkg *sourcePackage) add(t *testing.T, name string, source any) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			pkg.functions = append(pkg.functions, decl)
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				if declared, is := spec.(*ast.TypeSpec); is {
					pkg.types[declared.Name.Name] = append(pkg.types[declared.Name.Name], declared.Type)
					pkg.names[declared.Name.Name] = append(pkg.names[declared.Name.Name], typeNames(declared.Type)...)
				}
				if declared, is := spec.(*ast.ValueSpec); is && decl.Tok == token.VAR {
					pkg.variables = append(pkg.variables, declared)
				}
			}
		}
	}
}

// wayTo is the shortest way from a type to one of the targets, or nil.
func (pkg sourcePackage) wayTo(targets []string, from string) []string {
	seen, ways := map[string]bool{from: true}, [][]string{{from}}
	for len(ways) > 0 {
		way := ways[0]
		ways = ways[1:]
		last := way[len(way)-1]
		if slices.Contains(targets, last) {
			return way
		}
		for _, next := range pkg.names[last] {
			if !seen[next] {
				seen[next] = true
				ways = append(ways, append(slices.Clone(way), next))
			}
		}
	}
	return nil
}

// addReachable adds a type to reached, and every type that it leads to.
func (pkg sourcePackage) addReachable(from string, reached map[string]bool) {
	if reached[from] {
		return
	}
	reached[from] = true
	for _, next := range pkg.names[from] {
		pkg.addReachable(next, reached)
	}
}

// withAliases adds the other names of types to them: those declared as one of them, or as a pointer to one.
func (pkg sourcePackage) withAliases(names []string) []string {
	names = slices.Clone(names)
	for i := 0; i < len(names); i++ {
		for name, declared := range pkg.types {
			isAlias := func(expr ast.Expr) bool { return typeName(expr) == names[i] }
			if !slices.Contains(names, name) && slices.ContainsFunc(declared, isAlias) {
				names = append(names, name)
			}
		}
	}
	return names
}

// methodsOf counts the methods of an interface with those that it takes in. One of another package counts as one: that package cannot name a root.
func (pkg sourcePackage) methodsOf(name string, seen map[string]bool) int {
	if seen[name] {
		return 0
	}
	seen[name] = true
	count := 0
	for _, declared := range pkg.types[name] {
		structure, is := declared.(*ast.InterfaceType)
		if !is {
			continue
		}
		for _, method := range structure.Methods.List {
			if taken, isLocal := method.Type.(*ast.Ident); isLocal && len(pkg.types[taken.Name]) > 0 {
				count += pkg.methodsOf(taken.Name, seen)
			} else {
				count += max(1, len(method.Names))
			}
		}
	}
	return count
}

// sizeOf counts the method and field names of a struct type. A name that two files declare for two builds counts once, and an embedded field
// has the name of its type. Not seen: a method declared on an alias of the type, and what an embedded type brings with it.
func (pkg sourcePackage) sizeOf(name string) (int, int) {
	methods, fields := map[string]bool{}, map[string]bool{}
	for _, fn := range pkg.functions {
		if receiverOf(fn) == name {
			methods[fn.Name.Name] = true
		}
	}
	for _, declared := range pkg.types[name] {
		structure, is := declared.(*ast.StructType)
		if !is {
			continue
		}
		for _, field := range structure.Fields.List {
			if len(field.Names) == 0 {
				fields[typeName(field.Type)] = true
			}
			for _, fieldName := range field.Names {
				fields[fieldName.Name] = true
			}
		}
	}
	return len(methods), len(fields)
}

// madeBy are the types of the literals in an expression, and of what the functions of the package answer that it calls.
func (pkg sourcePackage) madeBy(value ast.Expr) []string {
	var names []string
	ast.Inspect(value, func(node ast.Node) bool {
		if literal, is := node.(*ast.CompositeLit); is && literal.Type != nil {
			names = append(names, typeNames(literal.Type)...)
		}
		call, isCall := node.(*ast.CallExpr)
		if !isCall {
			return true
		}
		called, isLocal := call.Fun.(*ast.Ident)
		if isLocal && called.Name == "new" {
			names = append(names, typeNames(call.Args[0])...)
		}
		for _, fn := range pkg.functions {
			if isLocal && fn.Recv == nil && fn.Name.Name == called.Name && fn.Type.Results != nil {
				names = append(names, typeNames(fn.Type.Results)...)
			}
		}
		return true
	})
	return names
}

func receiverOf(fn *ast.FuncDecl) string {
	if fn.Recv == nil {
		return ""
	}
	return typeName(fn.Recv.List[0].Type)
}

// nameOf is the name of a function, behind that of its receiver.
func nameOf(fn *ast.FuncDecl) string {
	return strings.TrimPrefix(receiverOf(fn)+"."+fn.Name.Name, ".")
}

// anyValues is how many values of any type a type holds.
func anyValues(expr ast.Expr) int {
	count := 0
	for _, name := range typeNames(expr) {
		if name == "any" {
			count++
		}
	}
	return count
}

// typeNames are the names of this package in a type expression, without those of fields, methods and parameters. An interface without a name
// is "any" as well. A field with two names counts twice.
func typeNames(expr ast.Node) []string {
	var names []string
	ast.Inspect(expr, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Field:
			for range max(1, len(node.Names)) {
				names = append(names, typeNames(node.Type)...)
			}
			return false
		case *ast.SelectorExpr:
			return false
		case *ast.InterfaceType:
			names = append(names, "any")
		case *ast.Ident:
			names = append(names, node.Name)
		}
		return true
	})
	return names
}
