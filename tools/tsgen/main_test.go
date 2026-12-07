package main

import (
	"strings"
	"testing"
)

type fuzzInner struct {
	Flag bool `json:"flag"`
}

type fuzzOuter struct {
	Name  string            `json:"name"`
	Count int               `json:"count"`
	Opt   string            `json:"opt,omitempty"`
	Ptr   *fuzzInner        `json:"ptr"`
	List  []fuzzInner       `json:"list"`
	Tags  map[string]string `json:"tags"`
	Mode  string            `json:"mode" tsenum:"a|b"`
	Skip  string            `json:"-"`
	priv  string
}

func TestRender(t *testing.T) {
	got, err := render([]entry{{Value: fuzzOuter{}, Endpoint: "GET /x"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"// Root payloads:\n//   fuzzOuter                GET /x\n",
		"export interface fuzzInner {\n  flag: boolean;\n}",
		"export interface fuzzOuter {\n" +
			"  name: string;\n" +
			"  count: number;\n" +
			"  opt?: string;\n" +
			"  ptr?: fuzzInner;\n" +
			"  list: fuzzInner[];\n" +
			"  tags: Record<string, string>;\n" +
			"  mode: \"a\" | \"b\";\n" +
			"}",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("output missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Skip") || strings.Contains(got, "priv") {
		t.Fatalf("skipped fields leaked into the output:\n%s", got)
	}
}

func TestRenderRejectsUnsupportedShapes(t *testing.T) {
	type withChan struct {
		C chan int `json:"c"`
	}
	if _, err := render([]entry{{Value: withChan{}}}); err == nil {
		t.Fatal("a chan field must abort generation")
	}
	type anonymous struct {
		Inner struct{ X int } `json:"inner"`
	}
	if _, err := render([]entry{{Value: anonymous{}}}); err == nil {
		t.Fatal("an anonymous struct must abort generation")
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	a, err := render(registry)
	if err != nil {
		t.Fatal(err)
	}
	b, err := render(registry)
	if err != nil {
		t.Fatal(err)
	}
	if a != b {
		t.Fatal("two runs produced different output")
	}
}
