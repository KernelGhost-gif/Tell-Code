package tell

import "strings"

// declareLivingShape is the interpreter declaration path for explicit
// collection contracts. Scalar and user-defined annotations continue through
// the established declaration implementation.
func (r *runtime) declareLivingShape(e *env, name string, value any, annotation string, constant bool) error {
	shape, err := ParseShapeDescriptor(annotation)
	if err != nil || !shape.isLivingShape() {
		return r.declare(e, name, value, annotation, constant)
	}
	if e.constants[name] {
		return fail("constant %q cannot be redeclared", name)
	}
	if previous, exists := e.types[name]; exists && !strings.EqualFold(previous, annotation) {
		return fail("%q is already annotated as %s", name, previous)
	}
	shaped, err := shapeCollectionValue(value, shape)
	if err != nil {
		return fail("type mismatch for %q: %v", name, err)
	}
	e.types[name] = annotation
	if constant {
		e.constants[name] = true
	}
	e.set(name, shaped)
	return nil
}

// assignLivingShape keeps a declared collection's contract on the underlying
// value even when the variable is rebound to another alias of that value.
func (r *runtime) assignLivingShape(e *env, name string, value any) error {
	if e.constants[name] {
		return fail("constant %q cannot be reassigned", name)
	}
	if annotation, exists := e.types[name]; exists {
		shape, err := ParseShapeDescriptor(annotation)
		if err == nil && shape.isLivingShape() {
			shaped, err := shapeCollectionValue(value, shape)
			if err != nil {
				return fail("type mismatch for %q: %v", name, err)
			}
			e.set(name, shaped)
			return nil
		}
	}
	return r.assign(e, name, value)
}
