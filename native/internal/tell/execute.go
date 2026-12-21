package tell

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

func (r *runtime) execute(nodes []node, e *env) error {
	for _, n := range nodes {
		if deadlineErr := r.checkDeadline(); deadlineErr != nil {
			return withSourceLocation(deadlineErr, r.filename, n.line, n.column)
		}
		var beforeBindings []TraceBinding
		if r.traceSink != nil { beforeBindings = r.traceBindings(e) }
		previous := traceLocation{}
		if r.traceSink != nil {
			previous = r.traceSink.pushLocation(n.line, n.column)
		}
		err := r.execNode(n, e)
		if r.traceSink != nil {
			r.traceSink.restoreLocation(previous)
		}
		locatedErr := err
		if err != nil {
			var control signal
			if !errors.As(err, &control) {
				locatedErr = withSourceLocation(err, r.filename, n.line, n.column)
			}
		}
		if r.traceSink != nil {
			r.traceStatement(n, e, locatedErr, beforeBindings)
		}
		if err != nil {
			var control signal
			if errors.As(err, &control) {
				return err
			}
			return locatedErr
		}
	}
	return nil
}

func (r *runtime) evalControlExpression(n node, e *env) (any, error) {
	if n.conditionExpr != nil {
		return r.evalExpression(n.conditionExpr, e)
	}
	return r.eval(n.condition, e)
}

func (r *runtime) execNode(n node, e *env) error {
	switch n.kind {
	case "if":
		v, err := r.evalControlExpression(n, e)
		if err != nil {
			return err
		}
		if truthy(v) {
			return r.execute(n.body, e)
		}
		return r.execute(n.otherwise, e)
	case "while":
		iterations := 0
		loopID := uint64(0)
		if r.traceSink != nil { loopID = r.traceSink.beginLoop(fmt.Sprintf("%s:%d:%d:%s", r.filename, n.line, n.column, n.kind)); defer r.traceSink.endLoop(loopID) }
		for {
			v, err := r.evalControlExpression(n, e)
			if err != nil {
				return err
			}
			if !truthy(v) {
				return nil
			}
			if iterations >= r.limits.MaxLoopIterations {
				return fail("this loop exceeded the configured limit of %d iterations", r.limits.MaxLoopIterations)
			}
			if deadlineErr := r.checkDeadline(); deadlineErr != nil {
				return deadlineErr
			}
			iterations++
			if r.traceSink != nil { r.traceSink.setLoopIteration(loopID, uint64(iterations)) }
			err = r.execute(n.body, e)
			if err != nil {
				var s signal
				if errors.As(err, &s) && s.kind == "continue" {
					continue
				}
				if errors.As(err, &s) && s.kind == "break" {
					return nil
				}
				return err
			}
		}
	case "repeat":
		v, err := r.evalControlExpression(n, e)
		if err != nil {
			return err
		}
		f, err := numberValue(v)
		if err != nil {
			return err
		}
		count := int(f)
		if count < 0 || count > r.limits.MaxLoopIterations {
			return fail("repeat count must be between 0 and %d", r.limits.MaxLoopIterations)
		}
		loopID := uint64(0)
		if r.traceSink != nil { loopID = r.traceSink.beginLoop(fmt.Sprintf("%s:%d:%d:%s", r.filename, n.line, n.column, n.kind)); defer r.traceSink.endLoop(loopID) }
		for i := 1; i <= count; i++ {
			if deadlineErr := r.checkDeadline(); deadlineErr != nil {
				return deadlineErr
			}
			if r.traceSink != nil { r.traceSink.setLoopIteration(loopID, uint64(i)) }
			e.set("_repeat_index", float64(i))
			err := r.execute(n.body, e)
			if err != nil {
				var s signal
				if errors.As(err, &s) && s.kind == "continue" {
					continue
				}
				if errors.As(err, &s) && s.kind == "break" {
					break
				}
				return err
			}
		}
		return nil
	case "for":
		v, err := r.evalControlExpression(n, e)
		if err != nil {
			return err
		}
		v = unwrapShapedCollection(v)
		items, ok := v.([]any)
		if tuple, isTuple := v.(tupleValue); isTuple {
			items, ok = []any(tuple), true
		}
		if set, isSet := v.(setValue); isSet {
			items, ok = []any(set), true
		}
		if !ok {
			if s, yes := v.(string); yes {
				items = make([]any, 0, r.limits.MaxLoopIterations+1)
				for _, c := range s {
					items = append(items, string(c))
					if len(items) > r.limits.MaxLoopIterations {
						break
					}
				}
			} else {
				return fail("for each needs a list, tuple, set, or text value")
			}
		}
		loopNames, _ := parseLoopNames(n.name)
		loopID := uint64(0)
		if r.traceSink != nil { loopID = r.traceSink.beginLoop(fmt.Sprintf("%s:%d:%d:%s", r.filename, n.line, n.column, n.kind)); defer r.traceSink.endLoop(loopID) }
		for index, item := range items {
			if index >= r.limits.MaxLoopIterations {
				return fail("for-each loop exceeded the configured limit of %d iterations", r.limits.MaxLoopIterations)
			}
			if deadlineErr := r.checkDeadline(); deadlineErr != nil {
				return deadlineErr
			}
			if r.traceSink != nil { r.traceSink.setLoopIteration(loopID, uint64(index+1)) }
			if err := bindLoopValues(e, loopNames, item); err != nil {
				return err
			}
			e.set("_current_item", item)
			err := r.execute(n.body, e)
			if err != nil {
				var s signal
				if errors.As(err, &s) && s.kind == "continue" {
					continue
				}
				if errors.As(err, &s) && s.kind == "break" {
					break
				}
				return err
			}
		}
		return nil
	case "function":
		requires, ensures, body := extractFunctionContracts(n.body)
		e.set(n.name, &userFunction{name: n.name, params: n.params, paramTypes: n.paramTypes, returnType: n.returnType, requires: requires, ensures: ensures, body: body, closure: e, runtime: r})
		return nil
	case "class":
		class := &userClass{name: n.name, methods: make(map[string]*userFunction)}
		if n.base != "" {
			value, err := e.get(n.base)
			if err != nil {
				return err
			}
			base, ok := value.(*userClass)
			if !ok {
				return fail("base type %q is not a class", n.base)
			}
			class.base = base
			class.constructor = base.constructor
		}
		hasConstructor := false
		for _, member := range n.body {
			requires, ensures, body := extractFunctionContracts(member.body)
			function := &userFunction{name: member.name, params: member.params, paramTypes: member.paramTypes, returnType: member.returnType, requires: requires, ensures: ensures, body: body, closure: e, runtime: r}
			if member.kind == "constructor" {
				if strings.ToLower(member.name) != strings.ToLower(n.name) {
					return fail("constructor name %q does not match class %q", member.name, n.name)
				}
				if hasConstructor {
					return fail("class %q has more than one constructor", n.name)
				}
				hasConstructor = true
				class.constructor = function
				continue
			}
			if _, exists := class.methods[member.name]; exists {
				return fail("class %q has duplicate method %q", n.name, member.name)
			}
			class.methods[member.name] = function
		}
		e.set(n.name, class)
		return nil
	case "constructor":
		return fail("a constructor can only be declared inside a class")
	case "try":
		err := r.execute(n.body, e)
		if err == nil {
			return nil
		}
		var s signal
		if errors.As(err, &s) {
			return err
		}
		e.set("error_message", err.Error())
		return r.execute(n.handler, e)
	case "statement":
		if n.simple != nil {
			return r.executeSimpleStatement(n.simple, e)
		}
		return r.statement(n.text, e)
	}
	return r.statement(n.text, e)
}

func (r *runtime) executeSimpleStatement(statement *simpleStatement, e *env) error {
	var value any
	var err error
	if statement.hasExpression {
		value, err = r.evalExpression(statement.expression, e)
		if err != nil {
			return err
		}
	}
	var targetValue any
	if statement.hasTarget {
		targetValue, err = r.evalExpression(statement.target, e)
		if err != nil {
			return err
		}
	}
	switch statement.kind {
	case "let":
		if len(statement.names) > 1 {
			values, ok := sequenceValues(value)
			if !ok {
				return fail("multiple assignment expects a list or tuple")
			}
			return r.assignMany(e, statement.names, values, statement.constant)
		}
		if statement.constant || statement.annotation != "" {
			return r.declareLivingShape(e, statement.names[0], value, statement.annotation, statement.constant)
		}
		return r.assignLivingShape(e, statement.names[0], value)
	case "call":
		return nil
	case "set":
		if len(statement.names) > 1 {
			values, ok := sequenceValues(value)
			if !ok {
				return fail("multiple assignment expects a list or tuple")
			}
			return r.assignMany(e, statement.names, values, false)
		}
		return r.assignLivingShape(e, statement.names[0], value)
	case "remember_field":
		instance, getErr := e.get("this")
		if getErr != nil {
			return fail("Remember ... as this.field can only be used in a method or constructor")
		}
		object, ok := instance.(*userInstance)
		if !ok {
			return fail("this is not an instance")
		}
		object.fields[statement.names[0]] = value
		return nil
	case "set_member":
		memberTarget := statement.target.(memberExpression)
		target, targetErr := r.evalExpression(memberTarget.value, e)
		if targetErr != nil {
			return targetErr
		}
		instance, ok := target.(*userInstance)
		if !ok {
			return fail("property assignment requires a Tell instance")
		}
		instance.fields[memberTarget.member] = value



	case "set_index":
		indexTarget := statement.target.(indexExpression)
		container, targetErr := r.evalExpression(indexTarget.value, e)
		if targetErr != nil { return targetErr }
		index, targetErr := r.evalExpression(indexTarget.index, e)
		if targetErr != nil { return targetErr }
		return collectionSetIndex(container, index, value)
	case "import_python":
		if permErr := r.checkPythonAllowed(); permErr != nil { return permErr }
		module, importErr := newPythonModule(statement.source)
		if importErr != nil { return fail("%v", importErr) }
		e.set(statement.names[0], module)
		return nil
	case "import_javascript":
		if permErr := r.checkJSAllowed(); permErr != nil { return permErr }
		module, importErr := newJavaScriptModule(statement.source)
		if importErr != nil { return fail("%v", importErr) }
		e.set(statement.names[0], module)
		return nil
	case "import_library":
		module, importErr := moduleValue(statement.source)
		if importErr != nil { return importErr }
		e.set(statement.names[0], module)
		return nil
	case "import_module":
		module, loadErr := r.loadTellModule(fmt.Sprint(value))
		if loadErr != nil { return loadErr }
		e.set(statement.names[0], module)
		return nil
	case "add":
		collection, getErr := e.get(statement.names[0])
		if getErr != nil { return getErr }
		updated, addErr := collectionAdd(collection, value)
		if addErr != nil { return fail("%q: %v", statement.names[0], addErr) }
		e.set(statement.names[0], updated)
		return nil
	case "remove":
		collection, getErr := e.get(statement.names[0])
		if getErr != nil { return getErr }
		updated, removeErr := collectionRemove(collection, value)
		if removeErr != nil { return fail("%q: %v", statement.names[0], removeErr) }
		e.set(statement.names[0], updated)
		return nil
	case "ask":
		_, err = fmt.Fprint(r.output, display(value))
		if err != nil { return err }
		line, readErr := r.reader.ReadString('\n')
		if readErr != nil && len(line) == 0 { return ioFailureAt(fmt.Errorf("cannot read standard input"), r.filename, statement.expression) }
		line = strings.TrimRight(line, "\r\n")
		e.set(statement.names[0], line)
		e.set("_last_answer", line)
		return nil
	case "read_file":
		path := fmt.Sprint(value)
		if permErr := r.checkFileRead(path); permErr != nil { return permErr }
		data, readErr := os.ReadFile(path)
		if readErr != nil { return ioFailureAt(fmt.Errorf("cannot read file %q", path), r.filename, statement.expression) }
		e.set(statement.names[0], string(data))
		return nil
	case "write_file":
		path := fmt.Sprint(targetValue)
		if permErr := r.checkFileWrite(path); permErr != nil { return permErr }
		if writeErr := os.WriteFile(path, []byte(display(value)), 0644); writeErr != nil {
			return ioFailureAt(fmt.Errorf("cannot write file %q", path), r.filename, statement.target)
		}
		return nil
	case "append_file":
		path := fmt.Sprint(targetValue)
		if permErr := r.checkFileWrite(path); permErr != nil { return permErr }
		file, openErr := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if openErr != nil { return ioFailureAt(fmt.Errorf("cannot append to file %q", path), r.filename, statement.target) }
		defer file.Close()
		_, writeErr := file.WriteString(display(value))
		if writeErr != nil { return ioFailureAt(fmt.Errorf("cannot append to file %q", path), r.filename, statement.target) }
		return nil
	case "print":
		_, err = fmt.Fprintln(r.output, display(value))
		return err
	case "expression":
		if r.echoResults {
			e.set("_", value)
			_, err = fmt.Fprintln(r.output, display(value))
		}
		return err
	case "check":
		if !truthy(value) {
			return fail("check failed: %s", statement.source)
		}
	case "return":
		return signal{kind: "return", value: value}
	case "raise":
		return fail("%s", display(value))
	case "break":
		return signal{kind: "break"}
	case "continue":
		return signal{kind: "continue"}
	case "requires":
		return fail("Requires can only be used inside a function, method, or constructor")
	case "ensures":
		return fail("Ensures can only be used inside a function, method, or constructor")
	case "pipeline":
		return r.execPipeline(statement.pipeline, e)
	default:
		return fail("unknown parsed statement %q", statement.kind)
	}
	return nil
}

var (
	reRemember   = regexp.MustCompile(`(?i)^remember\s+(.+?)\s+as\s+this\.([\p{L}_][\p{L}\p{N}_]*)$`)
	reTell       = regexp.MustCompile(`(?i)^tell\s+([\p{L}_][\p{L}\p{N}_]*)\s+to\s+([\p{L}_][\p{L}\p{N}_]*)(?:\s+with\s+(.+))?$`)
	reSetMember  = regexp.MustCompile(`(?i)^set\s+([\p{L}_][\p{L}\p{N}_]*)\.([\p{L}_][\p{L}\p{N}_]*)\s+to\s+(.+)$`)
	reImportTell = regexp.MustCompile(`(?i)^use the module\s+(.+?)\s+as\s+([\p{L}_][\p{L}\p{N}_]*)$`)
	reAsk        = regexp.MustCompile(`(?i)^ask\s+(.+?)\s+and\s+(?:save the answer as|put the answer in)\s+([\p{L}_][\p{L}\p{N}_]*)$`)
	reRead       = regexp.MustCompile(`(?i)^read the file\s+(.+?)\s+into\s+([\p{L}_][\p{L}\p{N}_]*)$`)
	reWrite      = regexp.MustCompile(`(?i)^write\s+(.+?)\s+to the file\s+(.+)$`)
	reAppend     = regexp.MustCompile(`(?i)^append\s+(.+?)\s+to the file\s+(.+)$`)
	reUse        = regexp.MustCompile(`(?i)^use the\s+([A-Za-z_]+)\s+library(?:\s+as\s+([\p{L}_][\p{L}\p{N}_]*))?$`)
	reSetItem    = regexp.MustCompile(`(?i)^set (?:the )?item at position (.+?) in ([\p{L}_][\p{L}\p{N}_]*) to (.+)$`)
	reSetKey     = regexp.MustCompile(`(?i)^set (?:the )?key (.+?) in ([\p{L}_][\p{L}\p{N}_]*) to (.+)$`)
	reAdd        = regexp.MustCompile(`(?i)^add\s+(.+?)\s+to\s+([\p{L}_][\p{L}\p{N}_]*)$`)
	reRemove     = regexp.MustCompile(`(?i)^remove\s+(.+?)\s+from\s+([\p{L}_][\p{L}\p{N}_]*)$`)
	reRaise      = regexp.MustCompile(`(?i)^raise an error saying\s+(.+)$`)
)

