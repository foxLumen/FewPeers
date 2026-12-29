package agent

import "testing"

func TestCalculateInMemory(t *testing.T) {
	text, _, err := executeTool("calculate", `{"expression":"(6500 - 2*198.5) / 3"}`, nil)
	if err != nil || text != "2034.33333333" {
		t.Fatal(text, err)
	}
	for _, s := range []string{`{"expression":"3/(2-2)"}`, `{"expression":"abc(12)"}`, `{"expression":"2; 9"}`, `{"expression":"1e500"}`} {
		if _, _, err := executeTool("calculate", s, nil); err == nil {
			t.Error("accepted", s)
		}
	}
}

func TestCalculatorDoesNotIgnoreCommentLikeOperators(t *testing.T) {
	for _, expression := range []string{"100//3+2", "100/*3*/+2", "50+2//9", "50/*+2*/"} {
		if result, err := calculate(expression); err == nil {
			t.Errorf("ignored part of %q and returned %q", expression, result)
		}
	}
	if result, err := calculate("100 / (3 + 2)"); err != nil || result != "20" {
		t.Error(result, err)
	}
}
