package tell

import (
	"bytes"
	"strings"
	"testing"
)

func TestBytecodeLivingShapesPreserveAliasesAndNestedContracts(t *testing.T) {
	source := "Let scores as list of number be [10, 20].\n" +
		"Let backup be scores.\n" +
		"Add 30 to backup.\n" +
		"Set scores[0] to 5.\n" +
		"Say backup[0].\n" +
		"For each score in backup:\n" +
		"    Say score.\n" +
		"End loop.\n" +
		"Let matrix as list of list of text be [[\"hello\"]].\n" +
		"Let row be matrix[0].\n" +
		"Add \"world\" to row.\n" +
		"Say matrix[0][1].\n" +
		"Let grades as dictionary of text to number be {\"Ada\": 100}.\n" +
		"Set grades[\"Grace\"] to 95.\n" +
		"Say grades[\"Grace\"]."
	want := "5\n5\n20\n30\nworld\n95\n"
	if got := runCompiled(t, source); got != want {
		t.Fatalf("Living Shapes bytecode output = %q, want %q", got, want)
	}
}

func TestBytecodeLivingShapeRejectsMutationThroughDynamicFunctionAlias(t *testing.T) {
	source := "To corrupt with values:\n" +
		"    Add \"wrong\" to values.\n" +
		"End function.\n" +
		"Let scores as list of number be [10, 20].\n" +
		"Let backup be scores.\n" +
		"corrupt(backup)."
	artifact, err := Compile(source, "living-shape-bytecode.tell")
	if err != nil {
		t.Fatalf("Compile should leave an untyped function parameter dynamically checked: %v", err)
	}
	var output bytes.Buffer
	err = RunBytecode(artifact, "living-shape-bytecode.tbc", bytes.NewReader(nil), &output)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "shape mismatch") {
		t.Fatalf("expected bytecode runtime Living Shape rejection, got %v (stdout %q)", err, output.String())
	}
}

func TestBytecodeContainerOnlyAnnotationsRemainUnwrapped(t *testing.T) {
	source := "Let values as set be {3, 1, 3}.\n" +
		"Say 1 is in values.\n" +
		"Say len(values)."
	if got, want := runCompiled(t, source), "true\n2\n"; got != want {
		t.Fatalf("container-only bytecode output = %q, want %q", got, want)
	}
}
