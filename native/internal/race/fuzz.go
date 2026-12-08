package race

import (
	"fmt"
	"math/rand"
	"strings"
)

type deterministicRNG struct{ source *rand.Rand }

func newDeterministicRNG(seed int64) *deterministicRNG {
	return &deterministicRNG{source: rand.New(rand.NewSource(seed))}
}

// GenerateProgram returns a small typed Tell program from the shared Go/TellC subset.
// It intentionally avoids imports, dynamic values, collections and host I/O.
func GenerateProgram(rng *deterministicRNG, iteration int) string {
	if rng == nil {
		rng = newDeterministicRNG(1)
	}
	assignments := 2 + rng.source.Intn(4) // 2–5 assignments plus one output line.
	lines := make([]string, 0, assignments+1)
	first := rng.source.Intn(21) - 10
	lines = append(lines, fmt.Sprintf("let number v0 be %d", first))
	operators := []string{"+", "-", "*"}
	for index := 1; index < assignments; index++ {
		left := rng.source.Intn(index)
		right := rng.source.Intn(9) + 1
		operator := operators[rng.source.Intn(len(operators))]
		if iteration%11 == 7 && index == assignments-1 {
			operator = "+"
		}
		lines = append(lines, fmt.Sprintf("let number v%d be v%d %s %d", index, left, operator, right))
	}
	lines = append(lines, fmt.Sprintf("say v%d", assignments-1))
	return strings.Join(lines, "\n") + "\n"
}

// Minimize removes source lines while preserving a caller-supplied failure predicate.
// The minimum line count bounds shrinking so exported examples remain easy to paste.
func Minimize(source string, minimumLines int, stillFails func(string) bool) string {
	if minimumLines < 1 {
		minimumLines = 1
	}
	lines := strings.Split(strings.TrimSuffix(source, "\n"), "\n")
	if len(lines) <= minimumLines || stillFails == nil {
		return source
	}
	granularity := 2
	for len(lines) > minimumLines {
		chunkSize := (len(lines) + granularity - 1) / granularity
		removed := false
		for start := 0; start < len(lines); start += chunkSize {
			end := start + chunkSize
			if end > len(lines) {
				end = len(lines)
			}
			if len(lines)-(end-start) < minimumLines {
				continue
			}
			candidateLines := append([]string(nil), lines[:start]...)
			candidateLines = append(candidateLines, lines[end:]...)
			candidate := strings.Join(candidateLines, "\n") + "\n"
			if stillFails(candidate) {
				lines = candidateLines
				if granularity > 2 {
					granularity--
				}
				removed = true
				break
			}
		}
		if removed {
			continue
		}
		if granularity >= len(lines) {
			break
		}
		granularity *= 2
		if granularity > len(lines) {
			granularity = len(lines)
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// preservesFuzzDivergence rejects shrink candidates that stop being valid Tell
// programs in the dynamic interpreter, even when two compilers reject them differently.
func preservesFuzzDivergence(options Options, test TestCase, pair []EngineName) bool {
	check := runSpecificEngines(options, test, pair...)
	if len(check) != 2 || !comparable(check[0]) || !comparable(check[1]) || !resultsDiffer(check[0], check[1]) {
		return false
	}
	if pair[0] == GoInterp || pair[1] == GoInterp {
		for _, result := range check {
			if result.Name == GoInterp {
				return result.Actual.ExitCode == 0
			}
		}
	}
	interpreter := executeEngine(options, GoInterp, test)
	return interpreter.Status == StatusPass && interpreter.Actual.ExitCode == 0
}
