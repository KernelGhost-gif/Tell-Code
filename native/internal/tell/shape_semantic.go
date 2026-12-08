package tell
func semanticBindingForType(annotation string)semanticBinding{binding:=semanticBinding{annotation:annotation};if shape,err:=ParseShapeDescriptor(annotation);err==nil&&shape.isLivingShape(){binding.shape=shapePointer(shape)};return binding}
func attachedCollectionShape(expr expression,bindings map[string]semanticBinding)*ShapeDescriptor{
 switch value:=expr.(type){
 case nameExpression:if binding,ok:=bindings[value.name];ok&&binding.shape!=nil{return shapePointer(*binding.shape)}
 case indexExpression:
  parent:=attachedCollectionShape(value.value,bindings);if parent==nil{return nil};var child ShapeDescriptor
  switch parent.Kind{case ShapeList,ShapeSet:child=shapeChild(parent.Element);case ShapeDictionary:child=shapeChild(parent.Value);default:return nil}
  if child.isLivingShape(){return shapePointer(child)}
 }
 return nil
}
func(a *semanticAnalyzer)checkExpressionShape(expr expression,expected ShapeDescriptor,bindings map[string]semanticBinding)error{
 if expected.Kind==ShapeAny||expr==nil{return nil}
 switch value:=expr.(type){
 case listExpression:
  if expected.Kind!=ShapeList{return fail("type mismatch: expected %s, got list",expected.String())};child:=shapeChild(expected.Element);for i,item:=range value.items{if err:=a.checkExpressionShape(item,child,bindings);err!=nil{return fail("list item %d: %v",i,err)}};return nil
 case setExpression:
  if expected.Kind!=ShapeSet{return fail("type mismatch: expected %s, got set",expected.String())};child:=shapeChild(expected.Element);for i,item:=range value.items{if err:=a.checkExpressionShape(item,child,bindings);err!=nil{return fail("set item %d: %v",i,err)}};return nil
 case dictionaryExpression:
  if expected.Kind!=ShapeDictionary{return fail("type mismatch: expected %s, got dictionary",expected.String())};keyShape,valueShape:=shapeChild(expected.Key),shapeChild(expected.Value)
  for i,key:=range value.keys{if err:=a.checkExpressionShape(key,keyShape,bindings);err!=nil{return fail("dictionary key %d: %v",i,err)};if i<len(value.values){if err:=a.checkExpressionShape(value.values[i],valueShape,bindings);err!=nil{return fail("dictionary value %d: %v",i,err)}}};return nil
 case conditionalExpression:if err:=a.checkExpressionShape(value.consequent,expected,bindings);err!=nil{return err};return a.checkExpressionShape(value.alternative,expected,bindings)
 case nameExpression:
  if binding,ok:=bindings[value.name];ok&&binding.shape!=nil{if !shapeDescriptorAccepts(expected,*binding.shape){return fail("type mismatch: expected %s, got %s",expected.String(),binding.shape.String())};return nil}
 case indexExpression:
  if actual:=attachedCollectionShape(value,bindings);actual!=nil{if !shapeDescriptorAccepts(expected,*actual){return fail("type mismatch: expected %s, got %s",expected.String(),actual.String())};return nil}
 }
 inferred,err:=a.infer(expr,bindings);if err!=nil{return err};if inferred==""||inferred=="any"{return nil};actual,err:=ParseShapeDescriptor(inferred);if err!=nil{return nil};if !shapeDescriptorAccepts(expected,actual){return fail("type mismatch: expected %s, got %s",expected.String(),actual.String())};return nil
}
func semanticBindingEqual(left,right semanticBinding)bool{if left.annotation!=right.annotation||left.inferred!=right.inferred{return false};if left.shape==nil||right.shape==nil{return left.shape==nil&&right.shape==nil};return left.shape.String()==right.shape.String()}
