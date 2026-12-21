package tell

import (
	"fmt"
	"math"
	"reflect"
	"strings"
)

// expression is an immutable syntax tree node. Parsing an expression never
// reads variables or performs an operation; evaluation is a separate pass.
type expression interface{ isExpression() }

type literalExpression struct{ token token }
type nameExpression struct { name string; line, column int }
type unaryExpression struct {
	operator string
	operand expression
	line, column int
}
type binaryExpression struct {
	operator string
	left, right expression
	line, column int
}
type conditionalExpression struct {
	consequent expression
	condition expression
	alternative expression
	line, column int
}
type listExpression struct{ items []expression }
type tupleExpression struct{ items []expression }
type setExpression struct{ items []expression }
type dictionaryExpression struct{ keys, values []expression }
type callArgument struct {
	name  string
	value expression
}
type callExpression struct {
	callee expression
	args []callArgument
	line, column int
}
type memberExpression struct {
	value expression
	member string
	line, column int
}
type indexExpression struct {
	value expression
	index expression
	start, end expression
	step expression
	isSlice bool
	line, column int
}

func (literalExpression) isExpression()    {}
func (nameExpression) isExpression()       {}
func (unaryExpression) isExpression()      {}
func (binaryExpression) isExpression()     {}
func (conditionalExpression) isExpression() {}
func (listExpression) isExpression()       {}
func (tupleExpression) isExpression()      {}
func (setExpression) isExpression()        {}
func (dictionaryExpression) isExpression() {}
func (callExpression) isExpression()       {}
func (memberExpression) isExpression()     {}
func (indexExpression) isExpression()      {}

type expressionParser struct {
	tokens []token
	pos    int
}

func parseTellExpressionAt(source string, sourceLine, sourceColumn int) (expression, error) {
	tokens, err := lex(source)
	if err != nil {
		return nil, err
	}
	for index := range tokens {
		originalLine := tokens[index].line
		tokens[index].line += sourceLine - 1
		if originalLine == 1 {
			tokens[index].column += sourceColumn - 1
		}
	}
	parser := &expressionParser{tokens: tokens}
	result, err := parser.parse()
	if err != nil {
		return nil, err
	}
	if parser.peek() != "eof" {
		unexpected := parser.tokens[parser.pos]
		return nil, fail("unexpected %q at line %d, column %d in expression", unexpected.text, unexpected.line, unexpected.column)
	}
	return result, nil
}

func (p *expressionParser) syntaxError(message string) error {
	current := p.tokens[p.pos]
	return fail("%s at line %d, column %d", message, current.line, current.column)
}

func (p *expressionParser) peek() string { return p.tokens[p.pos].kind }

func (p *expressionParser) peekNext() string {
	if p.pos+1 >= len(p.tokens) {
		return "eof"
	}
	return p.tokens[p.pos+1].kind
}

func (p *expressionParser) take() token {
	t := p.tokens[p.pos]
	if p.pos < len(p.tokens)-1 {
		p.pos++
	}
	return t
}

func (p *expressionParser) parse() (expression, error) { return p.parsePrecedence(1) }

func (p *expressionParser) parsePrecedence(min int) (expression, error) {
	left, err := p.parsePrefix()
	if err != nil {
		return nil, err
	}
	for {
		op := p.peek()
		prec := precedence(op)
		if prec == 0 || prec < min {
			break
		}
		operatorToken := p.take()
		if op == "=" { op = "==" }
		next := prec + 1
		if op == "**" {
			next = prec
		}
		right, err := p.parsePrecedence(next)
		if err != nil {
			return nil, err
		}
		left = binaryExpression{operator: op, left: left, right: right, line:operatorToken.line, column:operatorToken.column}
	}
	if min <= 1 && p.peek() == "if" {
		conditionalToken := p.take()
		condition, err := p.parsePrecedence(1)
		if err != nil {
			return nil, err
		}
		if p.peek() != "else" {
			return nil, p.syntaxError("expected else in conditional expression")
		}
		p.take()
		alternative, err := p.parsePrecedence(1)
		if err != nil {
			return nil, err
		}
		left = conditionalExpression{consequent:left, condition:condition, alternative:alternative, line:conditionalToken.line, column:conditionalToken.column}
	}
	return left, nil
}

func (p *expressionParser) parsePrefix() (expression, error) {
	t := p.take()
	var value expression
	switch t.kind {
	case "number", "string", "true", "false", "nothing":
		value = literalExpression{token: t}
	case "-", "+", "not", "~":
		operand, err := p.parsePrecedence(10)
		if err != nil {
			return nil, err
		}
		value = unaryExpression{operator: t.kind, operand: operand, line:t.line, column:t.column}
	case "(":
		if p.peek() == ")" {
			p.take()
			value = tupleExpression{items: []expression{}}
			break
		}
		first, err := p.parsePrecedence(1)
		if err != nil {
			return nil, err
		}
		if p.peek() == "," {
			items := []expression{first}
			for p.peek() == "," {
				p.take()
				if p.peek() == ")" {
					break
				}
				item, itemErr := p.parsePrecedence(1)
				if itemErr != nil {
					return nil, itemErr
				}
				items = append(items, item)
			}
			if p.peek() != ")" {
				return nil, p.syntaxError("expected ) after tuple")
			}
			p.take()
			value = tupleExpression{items: items}
		} else {
			if p.peek() != ")" {
				return nil, p.syntaxError("expected )")
			}
			p.take()
			value = first
		}
	case "[":
		items := []expression{}
		if p.peek() != "]" {
			firstItem, err := p.parsePrecedence(1)
			if err != nil {
				return nil, err
			}
			if p.peek() == "ident" && strings.EqualFold(p.tokens[p.pos].text, "for") {
				forToken := p.take()
				if p.peek() == "ident" && strings.EqualFold(p.tokens[p.pos].text, "each") {
					p.take()
				}
				if p.peek() != "ident" {
					return nil, p.syntaxError("expected loop variable name in list comprehension")
				}
				varName := p.take().text
				if p.peek() != "in" {
					return nil, p.syntaxError("expected 'in' in list comprehension")
				}
				p.take()
				iterable, iterErr := p.parsePrecedence(1)
				if iterErr != nil {
					return nil, iterErr
				}
				var filterExpr expression
				if p.peek() == "ident" && strings.EqualFold(p.tokens[p.pos].text, "where") {
					p.take()
					filterExpr, err = p.parsePrecedence(1)
					if err != nil {
						return nil, err
					}
				}
				if p.peek() != "]" {
					return nil, p.syntaxError("expected ] after list comprehension")
				}
				p.take()
				value = comprehensionExpression{
					element:  firstItem,
					name:     varName,
					iterable: iterable,
					filter:   filterExpr,
					line:     forToken.line,
					column:   forToken.column,
				}
				break
			}
			items = append(items, firstItem)
			for p.peek() == "," {
				p.take()
				if p.peek() == "]" {
					break
				}
				item, itemErr := p.parsePrecedence(1)
				if itemErr != nil {
					return nil, itemErr
				}
				items = append(items, item)
			}
		}
		if p.peek() != "]" {
			return nil, p.syntaxError("expected ]")
		}
		p.take()
		value = listExpression{items: items}
	case "{":
		keys, values := []expression{}, []expression{}
		if p.peek() == "}" {
			p.take()
			value = dictionaryExpression{keys: keys, values: values}
			break
		}
		first, err := p.parsePrecedence(1)
		if err != nil {
			return nil, err
		}
		if p.peek() == ":" {
			key := first
			for {
				p.take()
				item, itemErr := p.parsePrecedence(1)
				if itemErr != nil {
					return nil, itemErr
				}
				keys, values = append(keys, key), append(values, item)
				if p.peek() != "," {
					break
				}
				p.take()
				if p.peek() == "}" {
					break
				}
				key, err = p.parsePrecedence(1)
				if err != nil {
					return nil, err
				}
				if p.peek() != ":" {
					return nil, p.syntaxError("expected : in dictionary")
				}
			}
			if p.peek() != "}" {
				return nil, p.syntaxError("expected }")
			}
			p.take()
			value = dictionaryExpression{keys: keys, values: values}
		} else {
			items := []expression{first}
			for p.peek() == "," {
				p.take()
				if p.peek() == "}" {
					break
				}
				item, itemErr := p.parsePrecedence(1)
				if itemErr != nil {
					return nil, itemErr
				}
				items = append(items, item)
			}
			if p.peek() != "}" {
				return nil, p.syntaxError("expected } after set")
			}
			p.take()
			value = setExpression{items: items}
		}
	case "ident":
		value = nameExpression{name:t.text, line:t.line, column:t.column}
	default:
		return nil, fail("expected a value, found %q at line %d, column %d", t.text, t.line, t.column)
	}
	return p.parsePostfix(value)
}

func (p *expressionParser) parsePostfix(value expression) (expression, error) {
	for {
		switch p.peek() {
		case "(":
			callToken := p.take()
			args := []callArgument{}
			hasNamed := false
			if p.peek() != ")" {
				for {
					argument := callArgument{}
					if p.peek() == "ident" && p.peekNext() == "=" {
						argument.name = p.take().text
						p.take()
						hasNamed = true
					} else if hasNamed {
						return nil, p.syntaxError("positional arguments cannot follow named arguments")
					}
					arg, err := p.parsePrecedence(1)
					if err != nil {
						return nil, err
					}
					argument.value = arg
					args = append(args, argument)
					if p.peek() != "," {
						break
					}
					p.take()
					if p.peek() == ")" {
						break
					}
				}
			}
			if p.peek() != ")" {
				return nil, p.syntaxError("expected ) after arguments")
			}
			p.take()
			value = callExpression{callee:value, args:args, line:callToken.line, column:callToken.column}
		case ".":
			memberToken := p.take()
			if p.peek() != "ident" {
				return nil, p.syntaxError("expected a member name after .")
			}
			memberName := p.take()
			value = memberExpression{value:value, member:memberName.text, line:memberToken.line, column:memberToken.column}
		case "[":
			indexToken := p.take()
			part := indexExpression{value:value, line:indexToken.line, column:indexToken.column}
			if p.peek() != ":" && p.peek() != "]" {
				index, err := p.parsePrecedence(1)
				if err != nil {
					return nil, err
				}
				part.index = index
			}
			if p.peek() == ":" {
				part.isSlice = true
				p.take()
				if p.peek() != ":" && p.peek() != "]" {
					part.start = part.index
					part.index = nil
					var err error
					part.end, err = p.parsePrecedence(1)
					if err != nil {
						return nil, err
					}
				} else {
					part.start = part.index
					part.index = nil
				}
				if p.peek() == ":" {
					p.take()
					if p.peek() != "]" {
						var err error
						part.step, err = p.parsePrecedence(1)
						if err != nil {
							return nil, err
						}
					}
				}
			} else if part.index == nil {
				return nil, fail("expected an index or slice")
			}
			if p.peek() != "]" {
				return nil, p.syntaxError("expected ] after index")
			}
			p.take()
			value = part
		default:
			return value, nil
		}
	}
}


func expressionPosition(expr expression) (int, int) {
	switch value := expr.(type) {
	case literalExpression:
		return value.token.line, value.token.column
	case nameExpression:
		return value.line, value.column
	case unaryExpression:
		return value.line, value.column
	case binaryExpression:
		return expressionPosition(value.left)
	case conditionalExpression:
		return expressionPosition(value.consequent)
	case memberExpression:
		return expressionPosition(value.value)
	case callExpression:
		return expressionPosition(value.callee)
	case indexExpression:
		return expressionPosition(value.value)
	case listExpression:
		if len(value.items) > 0 { return expressionPosition(value.items[0]) }
	case comprehensionExpression:
		return value.line, value.column
	case tupleExpression:
		if len(value.items) > 0 { return expressionPosition(value.items[0]) }
	case setExpression:
		if len(value.items) > 0 { return expressionPosition(value.items[0]) }
	case dictionaryExpression:
		if len(value.keys) > 0 { return expressionPosition(value.keys[0]) }
	}
	return 0, 0
}

func (r *runtime) evalExpression(expr expression, e *env) (any, error) {
	switch x := expr.(type) {
	case literalExpression:
		switch x.token.kind {
		case "number":
			return parseFloatPortable(x.token.text)
		case "string":
			return r.interpolate(x.token.text, e), nil
		case "true":
			return true, nil
		case "false":
			return false, nil
		default:
			return nil, nil
		}
	case nameExpression:
		value, err := e.get(x.name)
		if err != nil {
			return nil, withSourceLocation(err, r.filename, x.line, x.column)
		}
		return value, nil
	case unaryExpression:
		value, err := r.evalExpression(x.operand, e)
		if err != nil {
			return nil, err
		}
		if x.operator == "not" {
			return !truthy(value), nil
		}
		if x.operator == "~" {
			result, err := bitwiseNot(value)
			if err != nil { return nil, withSourceLocation(err, r.filename, x.line, x.column) }
			return result, nil
		}
		n, err := numberValue(value)
		if err != nil {
			return nil, withSourceLocation(err, r.filename, x.line, x.column)
		}
		if x.operator == "-" {
			return -n, nil
		}
		return n, nil
	case conditionalExpression:
		condition, err := r.evalExpression(x.condition, e)
		if err != nil {
			return nil, err
		}
		if truthy(condition) {
			return r.evalExpression(x.consequent, e)
		}
		return r.evalExpression(x.alternative, e)
	case binaryExpression:
		left, err := r.evalExpression(x.left, e)
		if err != nil {
			return nil, err
		}
		if x.operator == "and" && !truthy(left) {
			return false, nil
		}
		if x.operator == "or" && truthy(left) {
			return true, nil
		}
		right, err := r.evalExpression(x.right, e)
		if err != nil {
			return nil, err
		}
		if x.operator == "and" || x.operator == "or" {
			return truthy(right), nil
		}
		result, err := applyBinary(x.operator, left, right)
		if err != nil {
			return nil, withSourceLocation(err, r.filename, x.line, x.column)
		}
		return result, nil
	case listExpression:
		items := make([]any, 0, len(x.items))
		for _, item := range x.items {
			value, err := r.evalExpression(item, e)
			if err != nil {
				return nil, err
			}
			items = append(items, value)
		}
		return items, nil
	case comprehensionExpression:
		return r.evalComprehension(x, e)
	case tupleExpression:
		items := make(tupleValue, 0, len(x.items))
		for _, item := range x.items {
			value, err := r.evalExpression(item, e)
			if err != nil {
				return nil, err
			}
			items = append(items, value)
		}
		return items, nil
	case setExpression:
		items := make([]any, 0, len(x.items))
		for _, item := range x.items {
			value, err := r.evalExpression(item, e)
			if err != nil {
				return nil, err
			}
			items = append(items, value)
		}
		return newSetValue(items), nil
	case dictionaryExpression:
		items := make(map[string]any, len(x.keys))
		for i, keyExpr := range x.keys {
			key, err := r.evalExpression(keyExpr, e)
			if err != nil {
				return nil, err
			}
			value, err := r.evalExpression(x.values[i], e)
			if err != nil {
				return nil, err
			}
			items[fmt.Sprint(key)] = value
		}
		return items, nil
	case callExpression:
		callee, err := r.evalExpression(x.callee, e)
		if err != nil {
			return nil, err
		}
		args := make([]any, 0, len(x.args))
		named := make(map[string]any)
		for _, argument := range x.args {
			arg, err := r.evalExpression(argument.value, e)
			if err != nil {
				return nil, err
			}
			if argument.name == "" {
				args = append(args, arg)
				continue
			}
			if _, exists := named[argument.name]; exists {
				return nil, fail("duplicate named argument %q", argument.name)
			}
			named[argument.name] = arg
		}
		if permErr := r.checkForeignCall(callee); permErr != nil {
			return nil, withSourceLocation(permErr, r.filename, x.line, x.column)
		}
		previousLine, previousColumn := r.callSiteLine, r.callSiteColumn
		r.callSiteLine, r.callSiteColumn = x.line, x.column
		result, err := invokeNamed(callee, args, named)
		r.callSiteLine, r.callSiteColumn = previousLine, previousColumn
		if err != nil {
			return nil, withSourceLocation(err, r.filename, x.line, x.column)
		}
		return result, nil
	case memberExpression:
		result, err := r.evalMemberExpression(x, e)
		if err != nil {
			return nil, withSourceLocation(err, r.filename, x.line, x.column)
		}
		return result, nil
	case indexExpression:
		result, err := r.evalIndexExpression(x, e)
		if err != nil {
			return nil, withSourceLocation(err, r.filename, x.line, x.column)
		}
		return result, nil
	}
	return nil, fail("unsupported expression node %T", expr)
}


func (r *runtime) evalMemberExpression(x memberExpression, e *env) (any, error) {
	value, err := r.evalExpression(x.value, e)
	if err != nil { return nil, err }
	switch object := value.(type) {
	case pythonModule:
		if strings.HasPrefix(x.member, "_") || !pythonIdentifier.MatchString(x.member) { return nil, fail("invalid or private Python member %q", x.member) }
		return pythonFunction{module: object.name, name: x.member, runtime: r, signature: r.foreignSignature("python", object.name, x.member)}, nil
	case javascriptModule:
		if strings.HasPrefix(x.member, "_") || !javaScriptIdentifier.MatchString(x.member) { return nil, fail("invalid or private JavaScript member %q", x.member) }
		return javascriptFunction{module: object.name, name: x.member, runtime: r, signature: r.foreignSignature("javascript", object.name, x.member)}, nil
	case map[string]any:
		member, ok := object[x.member]
		if !ok { return nil, fail("unknown member %q", x.member) }
		return member, nil
	case *userInstance:
		if member, ok := object.fields[x.member]; ok { return member, nil }
		method, ok := object.class.method(x.member)
		if !ok { return nil, fail("%s has no member %q", object.class.name, x.member) }
		receiver := object
		return namedCallable(func(args []any, named map[string]any) (any,error) { return method.callNamed(args, named, receiver) }), nil
	case *bytecodeInstance:
		return bytecodeMember(r, object, x.member, object.class.functions)
	case nil:
		return nil, fail("cannot access member on nothing")
	default:
		return nil, fail("this value has no member %q", x.member)
	}
}

func (r *runtime) evalIndexExpression(x indexExpression, e *env) (any,error) {
	value, err := r.evalExpression(x.value,e)
	if err != nil { return nil,err }
	if !x.isSlice {
		index,err:=r.evalExpression(x.index,e)
		if err!=nil { return nil,err }
		return indexValue(value,index)
	}
	var start,end *any
	if x.start!=nil {
		part,err:=r.evalExpression(x.start,e)
		if err!=nil { return nil,err }
		start=&part
	}
	if x.end!=nil {
		part,err:=r.evalExpression(x.end,e)
		if err!=nil { return nil,err }
		end=&part
	}
	stride:=1
	if x.step!=nil {
		part,err:=r.evalExpression(x.step,e)
		if err!=nil { return nil,err }
		n,err:=numberValue(part)
		if err!=nil { return nil,err }
		stride=int(n)
	}
	if stride==0 { return nil,fail("slice step cannot be zero") }
	switch value:=value.(type) {
	case []any:
		indices,err:=sliceIndices(len(value),start,end,stride)
		if err!=nil { return nil,err }
		result:=make([]any,0,len(indices))
		for _,index:=range indices { result=append(result,value[index]) }
		return result,nil
	case tupleValue:
		indices,err:=sliceIndices(len(value),start,end,stride)
		if err!=nil { return nil,err }
		result:=make(tupleValue,0,len(indices))
		for _,index:=range indices { result=append(result,value[index]) }
		return result,nil
	case string:
		runes:=[]rune(value)
		indices,err:=sliceIndices(len(runes),start,end,stride)
		if err!=nil { return nil,err }
		var result strings.Builder
		for _,index:=range indices { result.WriteRune(runes[index]) }
		return result.String(),nil
	default:
		return nil,fail("this value cannot be sliced")
	}
}

func indexValue(value, index any) (any, error) {
	value = unwrapShapedCollection(value)
	switch x := value.(type) {
	case []any:
		n, err := numberValue(index)
		if err != nil {
			return nil, err
		}
		i := int(n)
		if i < 0 {
			i += len(x)
		}
		if i < 0 || i >= len(x) {
			return nil, fail("list index out of range")
		}
		return x[i], nil
	case tupleValue:
		n, err := numberValue(index)
		if err != nil {
			return nil, err
		}
		i := int(n)
		if i < 0 {
			i += len(x)
		}
		if i < 0 || i >= len(x) {
			return nil, fail("tuple index out of range")
		}
		return x[i], nil
	case string:
		n, err := numberValue(index)
		if err != nil {
			return nil, err
		}
		runes := []rune(x)
		i := int(n)
		if i < 0 {
			i += len(runes)
		}
		if i < 0 || i >= len(runes) {
			return nil, fail("text index out of range")
		}
		return string(runes[i]), nil
	case map[string]any:
		found, ok := x[fmt.Sprint(index)]
		if !ok {
			return nil, fail("dictionary key %q was not found", display(index))
		}
		return found, nil
	default:
		return nil, fail("this value cannot be indexed")
	}
}

func bitwiseInteger(value any) (int64, error) {
	n, err := numberValue(value)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n < -9007199254740991 || n > 9007199254740991 {
		return 0, fail("bitwise operators require integers within the exact numeric range")
	}
	return int64(n), nil
}

func bitwiseNot(value any) (any, error) {
	n, err := bitwiseInteger(value)
	if err != nil { return nil, err }
	result := ^n
	if result < -9007199254740991 || result > 9007199254740991 { return nil, fail("bitwise result exceeds exact numeric range") }
	return float64(result), nil
}

func applyBinary(op string, a, b any) (any, error) {
	// Collection annotations wrap runtime values; operators work on the underlying values.
	a = unwrapShapedCollection(a)
	b = unwrapShapedCollection(b)
	if op == "&" || op == "|" || op == "^" || op == "<<" || op == ">>" {
		left, err := bitwiseInteger(a); if err != nil { return nil, err }
		right, err := bitwiseInteger(b); if err != nil { return nil, err }
		var result int64
		switch op {
		case "&": result = left & right
		case "|": result = left | right
		case "^": result = left ^ right
		case "<<", ">>":
			if right < 0 || right >= 64 { return nil, fail("shift count must be between 0 and 63") }
			if op == "<<" { result = left << uint(right); if (result >> uint(right)) != left { return nil, fail("bitwise shift overflow") } } else { result = left >> uint(right) }
		}
		if result < -9007199254740991 || result > 9007199254740991 { return nil, fail("bitwise result exceeds exact numeric range") }
		return float64(result), nil
	}
	if op == "and" || op == "or" {
		return truthy(b), nil
	}
	if op == "==" {
		return valuesEqual(a, b), nil
	}
	if op == "!=" {
		return !valuesEqual(a, b), nil
	}
	if op == "<" {
		return compare(a, b) < 0, nil
	}
	if op == ">" {
		return compare(a, b) > 0, nil
	}
	if op == "<=" {
		return compare(a, b) <= 0, nil
	}
	if op == ">=" {
		return compare(a, b) >= 0, nil
	}
	if op == "in" || op == "notin" {
		found := false
		switch container := b.(type) {
		case []any:
			for _, item := range container {
				if reflect.DeepEqual(a, item) {
					found = true
					break
				}
			}
		case tupleValue:
			for _, item := range container {
				if reflect.DeepEqual(a, item) {
					found = true
					break
				}
			}
		case setValue:
			found = setContains(container, a)
		case string:
			found = strings.Contains(container, fmt.Sprint(a))
		case map[string]any:
			_, found = container[fmt.Sprint(a)]
		}
		if op == "notin" {
			found = !found
		}
		return found, nil
	}
	if op == "+" {
		if text, ok := a.(string); ok {
			return text + display(b), nil
		}
		if left, ok := a.([]any); ok {
			right, ok := b.([]any)
			if !ok {
				return nil, fail("cannot add a list to this value")
			}
			result := append([]any(nil), left...)
			return append(result, right...), nil
		}
		if left, ok := a.(tupleValue); ok {
			right, ok := b.(tupleValue)
			if !ok {
				return nil, fail("cannot add a tuple to this value")
			}
			result := append(tupleValue(nil), left...)
			return append(result, right...), nil
		}
		left, err := numberValue(a)
		if err != nil {
			return nil, err
		}
		right, err := numberValue(b)
		return left + right, err
	}
	if op == "-" || op == "*" || op == "/" || op == "//" || op == "%" || op == "**" {
		left, err := numberValue(a)
		if err != nil {
			return nil, err
		}
		right, err := numberValue(b)
		if err != nil {
			return nil, err
		}
		switch op {
		case "-":
			return left - right, nil
		case "*":
			return left * right, nil
		case "/":
			if right == 0 {
				return nil, fail("division by zero")
			}
			return left / right, nil
		case "//":
			if right == 0 {
				return nil, fail("division by zero")
			}
			return math.Floor(left / right), nil
		case "%":
			if right == 0 {
				return nil, fail("division by zero")
			}
			return math.Mod(left, right), nil
		default:
			return math.Pow(left, right), nil
		}
	}
	return nil, fail("unsupported operator %q", op)
}
