package tell
import("fmt";"strings")
type ShapeKind string
const(
 ShapeAny ShapeKind="any"
 ShapeNumber ShapeKind="number"
 ShapeText ShapeKind="text"
 ShapeBoolean ShapeKind="boolean"
 ShapeNothing ShapeKind="nothing"
 ShapeTuple ShapeKind="tuple"
 ShapeList ShapeKind="list"
 ShapeSet ShapeKind="set"
 ShapeDictionary ShapeKind="dictionary"
)
// ShapeDescriptor is a recursive structural contract. Lists and sets use
// Element; dictionaries use Key and Value.
type ShapeDescriptor struct{Kind ShapeKind;Element,Key,Value *ShapeDescriptor}
func ParseShapeDescriptor(source string)(ShapeDescriptor,error){
 source=strings.ToLower(strings.TrimSpace(source))
 for _,kind:=range []ShapeKind{ShapeList,ShapeSet}{
  prefix:=string(kind)+" of "
  if strings.HasPrefix(source,prefix){child,err:=ParseShapeDescriptor(strings.TrimSpace(strings.TrimPrefix(source,prefix)));if err!=nil{return ShapeDescriptor{},err};return ShapeDescriptor{Kind:kind,Element:shapePointer(child)},nil}
 }
 if strings.HasPrefix(source,"dictionary of "){
  parts:=strings.TrimSpace(strings.TrimPrefix(source,"dictionary of "));index:=strings.Index(parts," to ")
  if index<0{return ShapeDescriptor{},fail("dictionary shape must use 'dictionary of key-shape to value-shape'")}
  key,err:=ParseShapeDescriptor(parts[:index]);if err!=nil{return ShapeDescriptor{},err};value,err:=ParseShapeDescriptor(parts[index+4:]);if err!=nil{return ShapeDescriptor{},err}
  return ShapeDescriptor{Kind:ShapeDictionary,Key:shapePointer(key),Value:shapePointer(value)},nil
 }
 switch source{
 case "any":return ShapeDescriptor{Kind:ShapeAny},nil
 case "number","decimal":return ShapeDescriptor{Kind:ShapeNumber},nil
 case "text":return ShapeDescriptor{Kind:ShapeText},nil
 case "boolean","bool":return ShapeDescriptor{Kind:ShapeBoolean},nil
 case "nothing","void":return ShapeDescriptor{Kind:ShapeNothing},nil
 case "tuple":return ShapeDescriptor{Kind:ShapeTuple},nil
 case "list":return ShapeDescriptor{Kind:ShapeList},nil
 case "set":return ShapeDescriptor{Kind:ShapeSet},nil
 case "dictionary","dict":return ShapeDescriptor{Kind:ShapeDictionary},nil
 default:return ShapeDescriptor{},fail("unknown type shape %q",source)
 }
}
func shapePointer(shape ShapeDescriptor)*ShapeDescriptor{copy:=cloneShapeDescriptor(shape);return &copy}
func cloneShapeDescriptor(shape ShapeDescriptor)ShapeDescriptor{if shape.Element!=nil{shape.Element=shapePointer(*shape.Element)};if shape.Key!=nil{shape.Key=shapePointer(*shape.Key)};if shape.Value!=nil{shape.Value=shapePointer(*shape.Value)};return shape}
func shapeChild(child *ShapeDescriptor)ShapeDescriptor{if child==nil{return ShapeDescriptor{Kind:ShapeAny}};return cloneShapeDescriptor(*child)}
func(s ShapeDescriptor)isCollection()bool{return s.Kind==ShapeList||s.Kind==ShapeSet||s.Kind==ShapeDictionary}
// isLivingShape distinguishes explicit recursive contracts from legacy
// container-only annotations ("list", "set", and "dictionary").
func(s ShapeDescriptor)isLivingShape()bool{
 switch s.Kind{case ShapeList,ShapeSet:return s.Element!=nil;case ShapeDictionary:return s.Key!=nil||s.Value!=nil;default:return false}
}
func(s ShapeDescriptor)String()string{
 switch s.Kind{
 case ShapeList:if s.Element==nil{return "list"};return "list of "+shapeChild(s.Element).String()
 case ShapeSet:if s.Element==nil{return "set"};return "set of "+shapeChild(s.Element).String()
 case ShapeDictionary:if s.Key==nil&&s.Value==nil{return "dictionary"};return "dictionary of "+shapeChild(s.Key).String()+" to "+shapeChild(s.Value).String()
 default:return string(s.Kind)
 }
}
func(s ShapeDescriptor)Validate(value any)error{return s.validateAt(value,"value")}
func(s ShapeDescriptor)validateAt(value any,path string)error{
 value=unwrapShapedCollection(value)
 switch s.Kind{
 case ShapeAny:return nil
 case ShapeNumber:switch value.(type){case float64,float32,int,int8,int16,int32,int64,uint,uint8,uint16,uint32,uint64:return nil}
 case ShapeText:if _,ok:=value.(string);ok{return nil}
 case ShapeBoolean:if _,ok:=value.(bool);ok{return nil}
 case ShapeNothing:if value==nil{return nil}
 case ShapeTuple:if _,ok:=value.(tupleValue);ok{return nil}
 case ShapeList:
  values,ok:=value.([]any);if !ok{break}
  if s.Element!=nil{child:=shapeChild(s.Element);for i,item:=range values{if err:=child.validateAt(item,fmt.Sprintf("%s[%d]",path,i));err!=nil{return err}}}
  return nil
 case ShapeSet:
  values,ok:=value.(setValue);if !ok{break}
  if s.Element!=nil{child:=shapeChild(s.Element);for i,item:=range values{if err:=child.validateAt(item,fmt.Sprintf("%s{%d}",path,i));err!=nil{return err}}}
  return nil
 case ShapeDictionary:
  values,ok:=value.(map[string]any);if !ok{break};keyShape,valueShape:=shapeChild(s.Key),shapeChild(s.Value)
  for key,item:=range values{if s.Key!=nil{if err:=keyShape.validateAt(key,path+" key");err!=nil{return err}};if s.Value!=nil{if err:=valueShape.validateAt(item,fmt.Sprintf("%s[%q]",path,key));err!=nil{return err}}}
  return nil
 }
 return fail("shape mismatch at %s: expected %s, got %s",path,s.String(),typeName(value))
}
type shapedCollection struct{shape ShapeDescriptor;value any;contracts []ShapeDescriptor}
func unwrapShapedCollection(value any)any{if w,ok:=value.(*shapedCollection);ok&&w!=nil{return w.value};return value}
func collectionContracts(value any)[]ShapeDescriptor{if w,ok:=value.(*shapedCollection);ok&&w!=nil{return w.contracts};return nil}
func shapeCollectionValue(value any,shape ShapeDescriptor)(any,error){
 shape=cloneShapeDescriptor(shape)
 if !shape.isLivingShape(){if err:=shape.Validate(value);err!=nil{return nil,err};return unwrapShapedCollection(value),nil}
 raw:=unwrapShapedCollection(value);if err:=shape.Validate(raw);err!=nil{return nil,err}
 if w,ok:=value.(*shapedCollection);ok&&w!=nil{
  for _,old:=range w.contracts{if old.String()==shape.String(){return w,nil}}
  nested,err:=attachNestedShapes(raw,shape);if err!=nil{return nil,err};w.value=nested;w.contracts=append(w.contracts,shape);if len(w.contracts)==1{w.shape=shape};return w,nil
 }
 nested,err:=attachNestedShapes(raw,shape);if err!=nil{return nil,err};return &shapedCollection{shape:shape,value:nested,contracts:[]ShapeDescriptor{shape}},nil
}
func attachValueForShape(value any,shape ShapeDescriptor)(any,error){if shape.isLivingShape(){return shapeCollectionValue(value,shape)};if err:=shape.Validate(value);err!=nil{return nil,err};return unwrapShapedCollection(value),nil}
func attachNestedShapes(value any,shape ShapeDescriptor)(any,error){
 switch shape.Kind{
 case ShapeList:
  values,ok:=value.([]any);if !ok{return nil,fail("expected %s",shape.String())};child:=shapeChild(shape.Element);if child.isLivingShape(){for i,item:=range values{v,err:=attachValueForShape(item,child);if err!=nil{return nil,fail("list item %d: %v",i,err)};values[i]=v}};return values,nil
 case ShapeSet:
  values,ok:=value.(setValue);if !ok{return nil,fail("expected %s",shape.String())};child:=shapeChild(shape.Element);if child.isLivingShape(){for i,item:=range values{v,err:=attachValueForShape(item,child);if err!=nil{return nil,fail("set item %d: %v",i,err)};values[i]=v}};return values,nil
 case ShapeDictionary:
  values,ok:=value.(map[string]any);if !ok{return nil,fail("expected %s",shape.String())};child:=shapeChild(shape.Value);if child.isLivingShape(){for k,item:=range values{v,err:=attachValueForShape(item,child);if err!=nil{return nil,fail("dictionary value %q: %v",k,err)};values[k]=v}};return values,nil
 default:return value,nil
 }
}
func applyCollectionChild(value any,contracts []ShapeDescriptor,kind ShapeKind)(any,error){
 for _,contract:=range contracts{if contract.Kind!=kind{continue};child:=ShapeDescriptor{Kind:ShapeAny};switch kind{case ShapeList,ShapeSet:child=shapeChild(contract.Element);case ShapeDictionary:child=shapeChild(contract.Value)};v,err:=attachValueForShape(value,child);if err!=nil{return nil,err};value=v};return value,nil
}
func collectionSetIndex(target,index,value any)error{
 wrapper,_:=target.(*shapedCollection);raw:=unwrapShapedCollection(target);contracts:=collectionContracts(target)
 switch collection:=raw.(type){
 case []any:
  n,err:=numberValue(index);if err!=nil{return err};position:=int(n);if position<0{position+=len(collection)};if position<0||position>=len(collection){return fail("list index out of range")};value,err=applyCollectionChild(value,contracts,ShapeList);if err!=nil{return err};collection[position]=value;if wrapper!=nil{wrapper.value=collection};return nil
 case map[string]any:
  key:=fmt.Sprint(index);for _,contract:=range contracts{if contract.Kind==ShapeDictionary{if err:=shapeChild(contract.Key).Validate(key);err!=nil{return fail("dictionary key: %v",err)}}};var err error;value,err=applyCollectionChild(value,contracts,ShapeDictionary);if err!=nil{return err};collection[key]=value;if wrapper!=nil{wrapper.value=collection};return nil
 default:return fail("this value does not support indexed assignment")
 }
}
func collectionAdd(target,item any)(any,error){
 wrapper,_:=target.(*shapedCollection);raw:=unwrapShapedCollection(target);contracts:=collectionContracts(target)
 switch values:=raw.(type){
 case []any:
  var err error;item,err=applyCollectionChild(item,contracts,ShapeList);if err!=nil{return nil,err};updated:=append(values,item);if wrapper!=nil{wrapper.value=updated;return wrapper,nil};return updated,nil
 case setValue:
  var err error;item,err=applyCollectionChild(item,contracts,ShapeSet);if err!=nil{return nil,err};if !setContains(values,item){updated:=append(values,item);if wrapper!=nil{wrapper.value=updated;return wrapper,nil};return updated,nil};return target,nil
 default:return nil,fail("this value does not support adding items")
 }
}
func collectionRemove(target,item any)(any,error){
 wrapper,_:=target.(*shapedCollection);raw:=unwrapShapedCollection(target)
 switch values:=raw.(type){
 case []any:for i,existing:=range values{if valuesEqual(existing,item){updated:=append(values[:i],values[i+1:]...);if wrapper!=nil{wrapper.value=updated;return wrapper,nil};return updated,nil}}
 case setValue:for i,existing:=range values{if valuesEqual(existing,item){updated:=append(values[:i],values[i+1:]...);if wrapper!=nil{wrapper.value=updated;return wrapper,nil};return updated,nil}}
 default:return nil,fail("this value does not support removing items")
 }
 return nil,fail("item %q was not found",display(item))
}
func shapeDescriptorAccepts(expected,actual ShapeDescriptor)bool{
 if expected.Kind==ShapeAny||actual.Kind==ShapeAny{return true};if expected.Kind!=actual.Kind{return false}
 switch expected.Kind{case ShapeList,ShapeSet:return shapeDescriptorAccepts(shapeChild(expected.Element),shapeChild(actual.Element));case ShapeDictionary:return shapeDescriptorAccepts(shapeChild(expected.Key),shapeChild(actual.Key))&&shapeDescriptorAccepts(shapeChild(expected.Value),shapeChild(actual.Value));default:return true}
}
