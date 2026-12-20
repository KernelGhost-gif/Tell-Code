package tell

import (
	"fmt"
	"sort"
	"strings"
)

// comprehensionExpression represents "[expr for each name in iterable [where cond]]".
type comprehensionExpression struct {
	element  expression
	name     string
	iterable expression
	filter   expression
	line     int
	column   int
}

func (comprehensionExpression) isExpression() {}

type pipelineStage struct {
	kind    string
	varName string
	expr    expression
	source  string
}

type pipelineSpec struct {
	source     expression
	sourceText string
	stages     []pipelineStage
	targetVar  string
	terminal   string // "", "print", "return"
}

func parsePipelineStatement(source string, line, column int) (*simpleStatement, bool) {
	rest, ok := prefixFold(source, "take ")
	if !ok || !strings.Contains(rest, ",") {
		return nil, false
	}
	parts := splitTop(rest, ",")
	if len(parts) < 2 {
		return nil, false
	}
	parseExpr := func(text string) (expression, bool) {
		text = strings.TrimSpace(text)
		if text == "" {
			return nil, false
		}
		offset := strings.Index(source, text)
		if offset < 0 {
			offset = 0
		}
		expr, err := parseTellExpressionAt(text, line, column+offset)
		return expr, err == nil
	}

	sourceText := strings.TrimSpace(parts[0])
	sourceExpr, validSource := parseExpr(sourceText)
	if !validSource {
		return nil, false
	}
	spec := &pipelineSpec{
		source:     sourceExpr,
		sourceText: sourceText,
	}
	for index := 1; index < len(parts); index++ {
		raw := strings.TrimSpace(parts[index])
		if raw == "" {
			continue
		}
		candidate := raw
		isLast := index == len(parts)-1
		if isLast {
			if stripped, hasAnd := prefixFold(raw, "and "); hasAnd {
				candidate = stripped
			}
			if varName, ok := prefixFold(candidate, "save as "); ok && identifier(varName) {
				spec.targetVar = varName
				continue
			}
			if varName, ok := prefixFold(candidate, "put in "); ok && identifier(varName) {
				spec.targetVar = varName
				continue
			}
			if strings.EqualFold(candidate, "say it") || strings.EqualFold(candidate, "show it") || strings.EqualFold(candidate, "print it") {
				spec.terminal = "print"
				continue
			}
			if strings.EqualFold(candidate, "give it back") || strings.EqualFold(candidate, "return it") {
				spec.terminal = "return"
				continue
			}
		}
		stage, stageOK := parsePipelineStage(candidate, parseExpr)
		if !stageOK {
			return nil, false
		}
		spec.stages = append(spec.stages, stage)
	}
	if len(spec.stages) == 0 && spec.targetVar == "" && spec.terminal == "" {
		return nil, false
	}
	return &simpleStatement{
		kind:     "pipeline",
		source:   source,
		pipeline: spec,
	}, true
}

func parsePipelineStage(text string, parseExpr func(string) (expression, bool)) (pipelineStage, bool) {
	low := strings.ToLower(strings.TrimSpace(text))
	switch low {
	case "sort":
		return pipelineStage{kind: "sort", source: text}, true
	case "sort descending":
		return pipelineStage{kind: "sort_desc", source: text}, true
	case "reverse":
		return pipelineStage{kind: "reverse", source: text}, true
	case "unique":
		return pipelineStage{kind: "unique", source: text}, true
	case "sum":
		return pipelineStage{kind: "sum", source: text}, true
	case "average":
		return pipelineStage{kind: "average", source: text}, true
	case "count":
		return pipelineStage{kind: "count", source: text}, true
	case "min":
		return pipelineStage{kind: "min", source: text}, true
	case "max":
		return pipelineStage{kind: "max", source: text}, true
	case "first":
		return pipelineStage{kind: "first", source: text}, true
	case "last":
		return pipelineStage{kind: "last", source: text}, true
	}
	if condText, ok := prefixFold(text, "keep where "); ok {
		expr, ok := parseExpr(condText)
		if !ok {
			return pipelineStage{}, false
		}
		return pipelineStage{kind: "filter", varName: "item", expr: expr, source: text}, true
	}
	if rest, ok := prefixFold(text, "keep using "); ok {
		expr, ok := parseExpr(rest)
		if !ok {
			return pipelineStage{}, false
		}
		return pipelineStage{kind: "filter_fn", expr: expr, source: text}, true
	}
	if rest, ok := prefixFold(text, "keep "); ok {
		name, condText, hasWhere := splitFoldOnce(rest, " where ")
		if hasWhere && identifier(name) {
			expr, ok := parseExpr(condText)
			if !ok {
				return pipelineStage{}, false
			}
			return pipelineStage{kind: "filter", varName: name, expr: expr, source: text}, true
		}
	}
	for _, prefix := range []string{"transform each to ", "map each to "} {
		if exprText, ok := prefixFold(text, prefix); ok {
			expr, ok := parseExpr(exprText)
			if !ok {
				return pipelineStage{}, false
			}
			return pipelineStage{kind: "map", varName: "item", expr: expr, source: text}, true
		}
	}
	for _, prefix := range []string{"transform ", "map "} {
		if rest, ok := prefixFold(text, prefix); ok {
			name, exprText, hasTo := splitFoldOnce(rest, " to ")
			if hasTo && identifier(name) {
				expr, ok := parseExpr(exprText)
				if !ok {
					return pipelineStage{}, false
				}
				return pipelineStage{kind: "map", varName: name, expr: expr, source: text}, true
			}
		}
	}
	if fnText, ok := prefixFold(text, "apply "); ok {
		expr, ok := parseExpr(fnText)
		if !ok {
			return pipelineStage{}, false
		}
		return pipelineStage{kind: "map_fn", expr: expr, source: text}, true
	}
	if countText, ok := prefixFold(text, "take first "); ok {
		expr, ok := parseExpr(countText)
		if !ok {
			return pipelineStage{}, false
		}
		return pipelineStage{kind: "take", expr: expr, source: text}, true
	}
	if countText, ok := prefixFold(text, "skip first "); ok {
		expr, ok := parseExpr(countText)
		if !ok {
			return pipelineStage{}, false
		}
		return pipelineStage{kind: "skip", expr: expr, source: text}, true
	}
	if sepText, ok := prefixFold(text, "join with "); ok {
		expr, ok := parseExpr(sepText)
		if !ok {
			return pipelineStage{}, false
		}
		return pipelineStage{kind: "join", expr: expr, source: text}, true
	}
	return pipelineStage{}, false
}

func (r *runtime) evalComprehension(x comprehensionExpression, e *env) (any, error) {
	sourceVal, err := r.evalExpression(x.iterable, e)
	if err != nil {
		return nil, err
	}
	items, err := r.iterableSlice(sourceVal, "comprehension")
	if err != nil {
		return nil, withSourceLocation(err, r.filename, x.line, x.column)
	}
	out := make([]any, 0, len(items))
	local := newEnv(e)
	for index, item := range items {
		if index >= r.limits.MaxLoopIterations {
			return nil, fail("comprehension exceeded the configured limit of %d iterations", r.limits.MaxLoopIterations)
		}
		if deadlineErr := r.checkDeadline(); deadlineErr != nil {
			return nil, deadlineErr
		}
		local.set(x.name, item)
		local.set("_current_item", item)
		if x.filter != nil {
			keep, filterErr := r.evalExpression(x.filter, local)
			if filterErr != nil {
				return nil, filterErr
			}
			if !truthy(keep) {
				continue
			}
		}
		value, elemErr := r.evalExpression(x.element, local)
		if elemErr != nil {
			return nil, elemErr
		}
		out = append(out, value)
	}
	return out, nil
}

func (r *runtime) iterableSlice(value any, context string) ([]any, error) {
	unwrapped := unwrapShapedCollection(value)
	if seq, ok := sequenceValues(unwrapped); ok {
		return seq, nil
	}
	if s, ok := unwrapped.(string); ok {
		out := make([]any, 0, len(s))
		for _, ch := range s {
			if len(out) >= r.limits.MaxLoopIterations {
				return nil, fail("%s exceeded the configured limit of %d iterations", context, r.limits.MaxLoopIterations)
			}
			out = append(out, string(ch))
		}
		return out, nil
	}
	return nil, fail("%s expects a list, tuple, set, or text value, got %s", context, typeName(value))
}

func (r *runtime) execPipeline(spec *pipelineSpec, e *env) error {
	current, err := r.evalExpression(spec.source, e)
	if err != nil {
		return err
	}
	for _, stage := range spec.stages {
		if deadlineErr := r.checkDeadline(); deadlineErr != nil {
			return deadlineErr
		}
		current, err = r.applyPipelineStage(stage, current, e)
		if err != nil {
			return err
		}
	}
	switch spec.terminal {
	case "return":
		return signal{kind: "return", value: current}
	case "print":
		_, err = fmt.Fprintln(r.output, display(current))
		return err
	}
	if spec.targetVar != "" {
		return r.assignLivingShape(e, spec.targetVar, current)
	}
	if r.echoResults {
		e.set("_", current)
		_, err = fmt.Fprintln(r.output, display(current))
		return err
	}
	return nil
}

func (r *runtime) applyPipelineStage(stage pipelineStage, current any, e *env) (any, error) {
	items, err := r.iterableSlice(current, "pipeline stage '"+stage.kind+"'")
	if err != nil {
		return nil, err
	}
	switch stage.kind {
	case "filter":
		out := make([]any, 0, len(items))
		local := newEnv(e)
		for index, item := range items {
			if index >= r.limits.MaxLoopIterations {
				return nil, fail("pipeline filter exceeded limit of %d iterations", r.limits.MaxLoopIterations)
			}
			if deadlineErr := r.checkDeadline(); deadlineErr != nil {
				return nil, deadlineErr
			}
			local.set(stage.varName, item)
			local.set("_current_item", item)
			keep, evalErr := r.evalExpression(stage.expr, local)
			if evalErr != nil {
				return nil, evalErr
			}
			if truthy(keep) {
				out = append(out, item)
			}
		}
		return out, nil
	case "filter_fn":
		fn, evalErr := r.evalExpression(stage.expr, e)
		if evalErr != nil {
			return nil, evalErr
		}
		if !isCallableValue(fn) {
			return nil, fail("keep using expects a function")
		}
		if permErr := r.checkForeignCall(fn); permErr != nil {
			return nil, permErr
		}
		out := make([]any, 0, len(items))
		for index, item := range items {
			if index >= r.limits.MaxLoopIterations {
				return nil, fail("pipeline filter exceeded limit of %d iterations", r.limits.MaxLoopIterations)
			}
			keep, callErr := invokeNamed(fn, []any{item}, nil)
			if callErr != nil {
				return nil, callErr
			}
			if truthy(keep) {
				out = append(out, item)
			}
		}
		return out, nil
	case "map":
		out := make([]any, 0, len(items))
		local := newEnv(e)
		for index, item := range items {
			if index >= r.limits.MaxLoopIterations {
				return nil, fail("pipeline map exceeded limit of %d iterations", r.limits.MaxLoopIterations)
			}
			if deadlineErr := r.checkDeadline(); deadlineErr != nil {
				return nil, deadlineErr
			}
			local.set(stage.varName, item)
			local.set("_current_item", item)
			mapped, evalErr := r.evalExpression(stage.expr, local)
			if evalErr != nil {
				return nil, evalErr
			}
			out = append(out, mapped)
		}
		return out, nil
	case "map_fn":
		fn, evalErr := r.evalExpression(stage.expr, e)
		if evalErr != nil {
			return nil, evalErr
		}
		if !isCallableValue(fn) {
			return nil, fail("apply expects a function")
		}
		if permErr := r.checkForeignCall(fn); permErr != nil {
			return nil, permErr
		}
		out := make([]any, len(items))
		for index, item := range items {
			if index >= r.limits.MaxLoopIterations {
				return nil, fail("pipeline map exceeded limit of %d iterations", r.limits.MaxLoopIterations)
			}
			mapped, callErr := invokeNamed(fn, []any{item}, nil)
			if callErr != nil {
				return nil, callErr
			}
			out[index] = mapped
		}
		return out, nil
	case "sort":
		out := append([]any(nil), items...)
		sort.SliceStable(out, func(i, j int) bool { return compare(out[i], out[j]) < 0 })
		return out, nil
	case "sort_desc":
		out := append([]any(nil), items...)
		sort.SliceStable(out, func(i, j int) bool { return compare(out[i], out[j]) > 0 })
		return out, nil
	case "reverse":
		out := append([]any(nil), items...)
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
		return out, nil
	case "unique":
		out := make([]any, 0, len(items))
		for _, item := range items {
			seen := false
			for _, existing := range out {
				if valuesEqual(existing, item) {
					seen = true
					break
				}
			}
			if !seen {
				out = append(out, item)
			}
		}
		return out, nil
	case "take":
		countVal, evalErr := r.evalExpression(stage.expr, e)
		if evalErr != nil {
			return nil, evalErr
		}
		n, numErr := numberValue(countVal)
		if numErr != nil {
			return nil, numErr
		}
		limit := int(n)
		if limit <= 0 {
			return []any{}, nil
		}
		if limit > len(items) {
			limit = len(items)
		}
		return append([]any(nil), items[:limit]...), nil
	case "skip":
		countVal, evalErr := r.evalExpression(stage.expr, e)
		if evalErr != nil {
			return nil, evalErr
		}
		n, numErr := numberValue(countVal)
		if numErr != nil {
			return nil, numErr
		}
		offset := int(n)
		if offset <= 0 {
			return append([]any(nil), items...), nil
		}
		if offset >= len(items) {
			return []any{}, nil
		}
		return append([]any(nil), items[offset:]...), nil
	case "count":
		return float64(len(items)), nil
	case "sum":
		total := 0.0
		for _, item := range items {
			n, numErr := numberValue(item)
			if numErr != nil {
				return nil, numErr
			}
			total += n
		}
		return total, nil
	case "average":
		if len(items) == 0 {
			return nil, fail("pipeline average needs at least one value")
		}
		total := 0.0
		for _, item := range items {
			n, numErr := numberValue(item)
			if numErr != nil {
				return nil, numErr
			}
			total += n
		}
		return total / float64(len(items)), nil
	case "min":
		return numericExtreme(items, false)
	case "max":
		return numericExtreme(items, true)
	case "first":
		if len(items) == 0 {
			return nil, fail("pipeline first cannot be used on an empty collection")
		}
		return items[0], nil
	case "last":
		if len(items) == 0 {
			return nil, fail("pipeline last cannot be used on an empty collection")
		}
		return items[len(items)-1], nil
	case "join":
		sepVal, evalErr := r.evalExpression(stage.expr, e)
		if evalErr != nil {
			return nil, evalErr
		}
		sep := display(sepVal)
		parts := make([]string, len(items))
		for i, item := range items {
			parts[i] = display(item)
		}
		return strings.Join(parts, sep), nil
	default:
		return nil, fail("unknown pipeline stage %q", stage.kind)
	}
}
