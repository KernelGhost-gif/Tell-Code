package tell
import("bytes";"strings";"testing")
func TestLivingShapeDescriptorsValidateRecursiveValues(t *testing.T){
 shape,err:=ParseShapeDescriptor("list of list of text");if err!=nil{t.Fatal(err)};if shape.String()!="list of list of text"{t.Fatal(shape.String())}
 if err:=shape.Validate([]any{[]any{"a","b"}});err!=nil{t.Fatal(err)};if err:=shape.Validate([]any{[]any{"a",float64(2)}});err==nil{t.Fatal("invalid nested value accepted")}
 dictionary,err:=ParseShapeDescriptor("dictionary of text to number");if err!=nil{t.Fatal(err)};if err:=dictionary.Validate(map[string]any{"Ada":float64(10)});err!=nil{t.Fatal(err)};if err:=dictionary.Validate(map[string]any{"Ada":"ten"});err==nil{t.Fatal("bad dictionary value accepted")}
}
func TestLivingShapeMutationContractsFollowAliases(t *testing.T){
 shape,_:=ParseShapeDescriptor("list of number");scores,err:=shapeCollectionValue([]any{float64(10),float64(20)},shape);if err!=nil{t.Fatal(err)};backup:=scores
 if _,err:=collectionAdd(backup,"wrong");err==nil{t.Fatal("Add through alias accepted text")};if err:=collectionSetIndex(scores,float64(0),"wrong");err==nil{t.Fatal("index write accepted text")}
 updated,err:=collectionAdd(backup,float64(30));if err!=nil{t.Fatal(err)};if updated!=scores{t.Fatal("shared collection identity changed")}
 values:=unwrapShapedCollection(scores).([]any);if len(values)!=3||values[2]!=float64(30){t.Fatalf("unexpected values %#v",values)}
}
func TestNestedLivingShapeAttachesContractToChildValue(t *testing.T){
 shape,_:=ParseShapeDescriptor("list of list of text");matrix,err:=shapeCollectionValue([]any{[]any{"hello"}},shape);if err!=nil{t.Fatal(err)};row:=unwrapShapedCollection(matrix).([]any)[0]
 if _,ok:=row.(*shapedCollection);!ok{t.Fatalf("nested collection unwrapped: %#v",row)};if _,err:=collectionAdd(row,float64(7));err==nil{t.Fatal("nested alias accepted number")};if _,err:=collectionAdd(row,"world");err!=nil{t.Fatal(err)}
}
func TestLivingDictionaryIndexWriteEnforcesValueShape(t *testing.T){
 shape,_:=ParseShapeDescriptor("dictionary of text to number");value,err:=shapeCollectionValue(map[string]any{"Ada":float64(10)},shape);if err!=nil{t.Fatal(err)}
 if err:=collectionSetIndex(value,"Grace","bad");err==nil{t.Fatal("dictionary accepted invalid value")};if err:=collectionSetIndex(value,"Grace",float64(20));err!=nil{t.Fatal(err)}
}
func TestAnalyzeLivingShapeStaticMutationChecksTrackAliases(t *testing.T){
 cases:=[]struct{name,source string}{
 {"Add alias","Let scores as list of number be [10, 20].\nLet backup be scores.\nAdd \"wrong\" to backup."},
 {"indexed alias","Let scores as list of number be [10, 20].\nLet backup be scores.\nSet scores[0] to \"wrong\"."},
 {"nested alias","Let matrix as list of list of text be [[\"hello\"]].\nLet row be matrix[0].\nAdd 12 to row."},
 {"dictionary value","Let grades as dictionary of text to number be {\"Ada\": 100}.\nSet grades[\"Grace\"] to \"bad\"."},
 }
 for _,test:=range cases{t.Run(test.name,func(t *testing.T){err:=Analyze(test.source,"living-shapes.tell");if err==nil||!strings.Contains(err.Error(),"type mismatch"){t.Fatalf("expected static mismatch, got %v",err)}})}
}
func TestLivingShapesKeepUntypedCollectionsDynamic(t *testing.T){
 source:="Let loose be [10].\nLet backup be loose.\nAdd \"dynamic\" to backup.\nSay loose."
 if err:=Analyze(source,"untyped.tell");err!=nil{t.Fatal(err)};var output bytes.Buffer
 if err:=RunWithIO(source,"untyped.tell",strings.NewReader(""),&output);err!=nil{t.Fatal(err)};if output.String()!="[10]\n"{t.Fatalf("untyped behavior changed: %q",output.String())}
}


func runParsedProgramWithoutStaticAnalysis(source string) (*runtime, error) {
	nodes, err := parse(source, "living-shape-runtime.tell")
	if err != nil {
		return nil, err
	}
	r := newRuntime("living-shape-runtime.tell", strings.NewReader(""), &bytes.Buffer{}, DefaultExecutionLimits())
	for _, statement := range nodes {
		if err := r.execNode(statement, r.global); err != nil {
			return r, err
		}
	}
	return r, nil
}

func TestLivingShapeRuntimeRejectsMutationThroughAlias(t *testing.T) {
	cases := []struct {
		name, source string
	}{
		{
			name: "Add through alias",
			source: "Let scores as list of number be [10, 20].\nLet backup be scores.\nAdd \"wrong\" to backup.",
		},
		{
			name: "indexed Set through either name",
			source: "Let scores as list of number be [10, 20].\nLet backup be scores.\nSet scores[0] to \"wrong\".",
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := runParsedProgramWithoutStaticAnalysis(test.source)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), "shape mismatch") {
				t.Fatalf("expected runtime shape mismatch, got %v", err)
			}
		})
	}
}

func TestLivingShapeRuntimeMutationThroughAliasUpdatesOriginal(t *testing.T) {
	source := "Let scores as list of number be [10, 20].\nLet backup be scores.\nAdd 30 to backup."
	r, err := runParsedProgramWithoutStaticAnalysis(source)
	if err != nil {
		t.Fatal(err)
	}
	value, err := r.global.get("scores")
	if err != nil {
		t.Fatal(err)
	}
	collection, ok := unwrapShapedCollection(value).([]any)
	if !ok || len(collection) != 3 || collection[2] != float64(30) {
		t.Fatalf("mutation through alias did not update original value: %#v", unwrapShapedCollection(value))
	}
	backup, err := r.global.get("backup")
	if err != nil {
		t.Fatal(err)
	}
	if value != backup {
		t.Fatal("alias no longer points at the same shaped collection")
	}
}

func TestSetAlgebraAcceptsAnnotatedSets(t *testing.T) {
	source := strings.Join([]string{
		`Let approved as set be {"ap-south-1", "eu-west-1", "us-east-1"}.`,
		`Let requested as set be {"ap-south-1", "ca-central-1"}.`,
		`Let merged be union(approved, requested).`,
		`Let common be intersection(approved, requested).`,
		`Let needs_approval be difference(requested, approved).`,
	}, "\n")
	r, err := runParsedProgramWithoutStaticAnalysis(source)
	if err != nil {
		t.Fatalf("set algebra rejected annotated sets: %v", err)
	}
	for name, want := range map[string]int{
		"merged": 3,
		"common": 1,
		"needs_approval": 1,
	} {
		value, err := r.global.get(name)
		if err != nil {
			t.Fatalf("get %s: %v", name, err)
		}
		values, ok := unwrapShapedCollection(value).(setValue)
		if !ok {
			t.Fatalf("%s returned %T, want setValue", name, unwrapShapedCollection(value))
		}
		if len(values) != want {
			t.Fatalf("%s has %d values, want %d: %#v", name, len(values), want, values)
		}
	}
}


func TestContainerOnlyAnnotationsKeepLegacyCollectionValues(t *testing.T) {
	tests := []struct { name, binding, source, kind string }{
		{"set", "values", "Let values as set be {3, 1, 3}.", "set"},
		{"list", "rows", "Let rows as list be [[1], [2]].", "list"},
		{"dictionary", "grades", "Let grades as dictionary be {\"Ada\": 100}.", "dictionary"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			r, err := runParsedProgramWithoutStaticAnalysis(test.source)
			if err != nil { t.Fatal(err) }
			value, err := r.global.get(test.binding)
			if err != nil { t.Fatal(err) }
			if _, wrapped := value.(*shapedCollection); wrapped { t.Fatalf("container-only annotation unexpectedly attached a Living Shape: %#v", value) }
			switch test.kind {
			case "set": if _, ok := value.(setValue); !ok { t.Fatalf("got %T, want setValue", value) }
			case "list": if _, ok := value.([]any); !ok { t.Fatalf("got %T, want []any", value) }
			case "dictionary": if _, ok := value.(map[string]any); !ok { t.Fatalf("got %T, want map[string]any", value) }
			}
		})
	}
}

func TestParseContainerOnlyAndLivingShapeCanonicalNames(t *testing.T) {
	for source, want := range map[string]string{
		"list":"list", "set":"set", "dictionary":"dictionary",
		"list of number":"list of number", "set of number":"set of number",
		"dictionary of text to number":"dictionary of text to number",
	} {
		shape, err := ParseShapeDescriptor(source)
		if err != nil { t.Fatalf("%s: %v", source, err) }
		if got := shape.String(); got != want { t.Fatalf("%s canonicalized to %q, want %q", source, got, want) }
		wantLiving := source!="list" && source!="set" && source!="dictionary"
		if shape.isLivingShape()!=wantLiving { t.Fatalf("%s Living Shape flag mismatch", source) }
	}
}
