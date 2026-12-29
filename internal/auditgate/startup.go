package auditgate

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// CompareServiceTypes reports every service type that is registered but not declared, declared but not registered, or
// registered or declared twice. A declared type that is optional may be absent from the registered instances.
func CompareServiceTypes(declared, registered, optional []any) error {
	declaredSet := make(map[reflect.Type]bool, len(declared))
	var problems []string
	for _, service := range declared {
		kind := reflect.TypeOf(service)
		if declaredSet[kind] {
			problems = append(problems, fmt.Sprintf("%v is declared twice", kind))
		}
		declaredSet[kind] = true
	}
	optionalSet := make(map[reflect.Type]bool, len(optional))
	for _, service := range optional {
		optionalSet[reflect.TypeOf(service)] = true
	}
	seen := make(map[reflect.Type]bool, len(registered))
	for _, service := range registered {
		kind := reflect.TypeOf(service)
		switch {
		case !declaredSet[kind]:
			problems = append(problems, fmt.Sprintf("%v is registered but not declared in boundServiceTypes", kind))
		case seen[kind]:
			problems = append(problems, fmt.Sprintf("%v is registered twice", kind))
		}
		seen[kind] = true
	}
	for _, service := range declared {
		kind := reflect.TypeOf(service)
		if !seen[kind] && !optionalSet[kind] {
			problems = append(problems, fmt.Sprintf("%v is declared in boundServiceTypes but not registered", kind))
		}
	}
	if len(problems) == 0 {
		return nil
	}
	sort.Strings(problems)
	return fmt.Errorf("registered services differ from boundServiceTypes: %s", strings.Join(problems, "; "))
}

// HandleFailure applies the startup policy to an audit check failure. A
// development host is the only profile an audit gateway can front, so only
// there does a stale allowlist stop startup; elsewhere remote audit access is
// simply unavailable and the host keeps running.
func HandleFailure(err error, strict bool, warn, fatal func(error)) {
	if err == nil {
		return
	}
	if strict {
		fatal(err)
		return
	}
	warn(err)
}
