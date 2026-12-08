package jira

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func text(s string, marks ...Mark) *Node { return &Node{Type: "text", Text: s, Marks: marks} }
func para(c ...*Node) *Node              { return &Node{Type: "paragraph", Content: c} }
func doc(c ...*Node) *Doc                { return &Doc{Type: "doc", Version: 1, Content: c} }
func li(c ...*Node) *Node                { return &Node{Type: "listItem", Content: c} }
func link(href string) Mark              { return Mark{Type: "link", Attrs: map[string]any{"href": href}} }

var (
	strong = Mark{Type: "strong"}
	em     = Mark{Type: "em"}
	strike = Mark{Type: "strike"}
	code   = Mark{Type: "code"}
)

func richDoc() *Doc {
	return doc(
		&Node{Type: "heading", Attrs: map[string]any{"level": 1}, Content: []*Node{text("Overview")}},
		para(text("Plain "), text("bold", strong), text(" and "), text("italic", em), text(" and "),
			text("gone", strike), text(" and "), text("code()", code), text(" and "), text("a link", link("https://example.com/a")), text(".")),
		para(text("bold italic", strong, em), text(" then "), text("linked bold", link("https://x.io"), strong)),
		&Node{Type: "heading", Attrs: map[string]any{"level": 3}, Content: []*Node{text("Steps")}},
		&Node{Type: "orderedList", Content: []*Node{
			li(para(text("First"))),
			li(para(text("Second")), &Node{Type: "bulletList", Content: []*Node{
				li(para(text("nested a"))),
				li(para(text("nested b")), &Node{Type: "bulletList", Content: []*Node{li(para(text("deeper")))}}),
			}}),
			li(para(text("Third"))),
		}},
		&Node{Type: "bulletList", Content: []*Node{li(para(text("one"))), li(para(text("two")))}},
		&Node{Type: "codeBlock", Attrs: map[string]any{"language": "go"}, Content: []*Node{text("func main() {\n\tfmt.Println(\"```\")\n}")}},
		&Node{Type: "blockquote", Content: []*Node{para(text("Quoted "), text("text", strong)), para(text("second para"))}},
		&Node{Type: "rule"},
		para(text("line one"), &Node{Type: "hardBreak"}, text("line two")),
		para(&Node{Type: "inlineCard", Attrs: map[string]any{"url": "https://jira.example.com/browse/ENG-1"}}),
		&Node{Type: "orderedList", Attrs: map[string]any{"order": 3}, Content: []*Node{li(para(text("three"))), li(para(text("four")))}},
		&Node{Type: "heading", Attrs: map[string]any{"level": 6}, Content: []*Node{text("Tiny")}},
		para(text("Specials: a * b _c_ [x] `y` ~z~ <tag> snake_case \\ path")),
		para(text("# not a heading")),
		para(text("1. not a list")),
		para(text("- not a bullet")),
		&Node{Type: "table", Attrs: map[string]any{"isNumberColumnEnabled": false, "layout": "default"}, Content: []*Node{
			{Type: "tableRow", Content: []*Node{
				{Type: "tableHeader", Attrs: map[string]any{}, Content: []*Node{para(text("Name"))}},
				{Type: "tableHeader", Attrs: map[string]any{}, Content: []*Node{para(text("Value"))}},
			}},
			{Type: "tableRow", Content: []*Node{
				{Type: "tableCell", Attrs: map[string]any{}, Content: []*Node{para(text("a|b"))}},
				{Type: "tableCell", Attrs: map[string]any{}, Content: []*Node{para(text("2", strong))}},
			}},
		}},
		&Node{Type: "mediaSingle", Attrs: map[string]any{"layout": "center"}, Content: []*Node{
			{Type: "media", Attrs: map[string]any{"id": "abc-123", "type": "file", "collection": "jira-1"}},
		}},
	)
}

func TestADFToMarkdownRich(t *testing.T) {
	md := ADFToMarkdown(mustJSON(t, richDoc()))
	for _, want := range []string{
		"# Overview",
		"Plain **bold** and _italic_ and ~~gone~~ and `code()` and [a link](https://example.com/a).",
		"**_bold italic_** then [**linked bold**](https://x.io)",
		"### Steps",
		"1. First\n2. Second\n   - nested a\n   - nested b\n     - deeper\n3. Third",
		"- one\n- two",
		"````go\nfunc main() {\n\tfmt.Println(\"```\")\n}\n````",
		"> Quoted **text**\n>\n> second para",
		"---",
		"line one  \nline two",
		"<https://jira.example.com/browse/ENG-1>",
		"3. three\n4. four",
		"###### Tiny",
		`Specials: a \* b \_c\_ \[x\] \` + "`y\\`" + ` \~z\~ \<tag> snake_case \\ path`,
		`\# not a heading`,
		`1\. not a list`,
		`\- not a bullet`,
		"| Name | Value |\n| --- | --- |\n| a\\|b | **2** |",
		`<!-- adf:{"type":"mediaSingle"`,
	} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown missing %q\n--- got ---\n%s", want, md)
		}
	}
}

func TestADFToMarkdownExtras(t *testing.T) {
	d := doc(
		para(&Node{Type: "mention", Attrs: map[string]any{"id": "acc-1", "text": "@Lee Pavelich"}}, text(" please review "),
			&Node{Type: "emoji", Attrs: map[string]any{"shortName": ":rocket:", "text": "🚀"}}),
		&Node{Type: "taskList", Attrs: map[string]any{"localId": "l"}, Content: []*Node{
			{Type: "taskItem", Attrs: map[string]any{"localId": "a", "state": "DONE"}, Content: []*Node{text("ship it")}},
			{Type: "taskItem", Attrs: map[string]any{"localId": "b", "state": "TODO"}, Content: []*Node{text("tell people")}},
		}},
		&Node{Type: "panel", Attrs: map[string]any{"panelType": "info"}, Content: []*Node{para(text("Heads up"))}},
		&Node{Type: "expand", Attrs: map[string]any{"title": "Details"}, Content: []*Node{para(text("hidden"))}},
	)
	got := ADFToMarkdown(mustJSON(t, d))
	want := "@Lee Pavelich please review 🚀\n\n- [x] ship it\n- [ ] tell people\n\n> Heads up\n\n**Details**\n\nhidden"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestADFToMarkdownNullAndString(t *testing.T) {
	for in, want := range map[string]string{"": "", "null": "", `"plain v2 text"`: "plain v2 text", `{"type":"doc","version":1,"content":[]}`: ""} {
		if got := ADFToMarkdown(json.RawMessage(in)); got != want {
			t.Errorf("ADFToMarkdown(%q) = %q, want %q", in, got, want)
		}
	}
	if got := string(MarkdownToADFJSON("  \n")); got != "null" {
		t.Errorf("blank markdown should clear description, got %s", got)
	}
}

// normalize re-encodes a document so attrs and mark order compare equal.
func normalize(t *testing.T, v any) any {
	t.Helper()
	var d Doc
	if err := json.Unmarshal(mustJSON(t, v), &d); err != nil {
		t.Fatal(err)
	}
	var walk func(ns []*Node)
	walk = func(ns []*Node) {
		for _, n := range ns {
			n.Marks = sortMarks(n.Marks)
			if n.Type == "taskList" || n.Type == "taskItem" {
				delete(n.Attrs, "localId")
			}
			walk(n.Content)
		}
	}
	walk(d.Content)
	var out any
	json.Unmarshal(mustJSON(t, d), &out)
	return out
}

func TestADFRoundTrip(t *testing.T) {
	orig := richDoc()
	md := ADFToMarkdown(mustJSON(t, orig))
	back := MarkdownToADF(md)
	if a, b := normalize(t, orig), normalize(t, back); !reflect.DeepEqual(a, b) {
		ga, _ := json.MarshalIndent(a, "", " ")
		gb, _ := json.MarshalIndent(b, "", " ")
		t.Fatalf("round trip mismatch\nmarkdown:\n%s\n--- want ---\n%s\n--- got ---\n%s", md, ga, gb)
	}
	if md2 := NodeToMarkdown(&Node{Type: "doc", Content: back.Content}); md2 != md {
		t.Fatalf("markdown not stable:\n%s\n---\n%s", md, md2)
	}
}

func TestMarkdownRoundTripStable(t *testing.T) {
	cases := []string{
		"Hello **world**",
		"## Notes\n\nUpdated description",
		"- a\n- b\n  - c\n    1. d\n    2. e",
		"1. one\n2. two\n\nAfter list",
		"```ts\nconst a = 1;\n\n// blank line kept\n```",
		"> quote line\n> continued",
		"Text with [link](https://example.com?q=a_b) and `code` and ~~strike~~",
		"- [ ] todo\n- [x] done",
		"| A | B |\n| --- | --- |\n| 1 | 2 |",
		"multi  \nline",
		"snake_case_name and 2 * 3",
		"***both***",
		"<https://example.com/card>",
		"Visit https://example.com/path.",
	}
	for _, md := range cases {
		once := NodeToMarkdown(&Node{Type: "doc", Content: MarkdownToADF(md).Content})
		twice := NodeToMarkdown(&Node{Type: "doc", Content: MarkdownToADF(once).Content})
		if once != twice {
			t.Errorf("unstable round trip for %q:\n%q\n%q", md, once, twice)
		}
	}
}

func TestMarkdownToADFStructure(t *testing.T) {
	d := MarkdownToADF("# Title\n\nSome *em* and **strong** text\nnext line\n\n- item one\n- item **two**\n  - nested\n\n2. two\n3. three\n\n```\nraw *not em*\n```\n\n---\n\n> quoted\n\n- [x] done\n- [ ] todo")
	got := mustJSON(t, d)
	var back Doc
	json.Unmarshal(got, &back)
	types := []string{}
	for _, n := range back.Content {
		types = append(types, n.Type)
	}
	want := []string{"heading", "paragraph", "bulletList", "orderedList", "codeBlock", "rule", "blockquote", "taskList"}
	if !reflect.DeepEqual(types, want) {
		t.Fatalf("block types = %v, want %v", types, want)
	}
	p := back.Content[1].Content
	if p[1].Text != "em" || p[1].Marks[0].Type != "em" || p[3].Text != "strong" || p[3].Marks[0].Type != "strong" {
		t.Fatalf("inline marks wrong: %s", mustJSON(t, p))
	}
	if p[5].Type != "hardBreak" {
		t.Fatalf("soft newline should become hardBreak: %s", mustJSON(t, p))
	}
	nested := back.Content[2].Content[1].Content
	if len(nested) != 2 || nested[1].Type != "bulletList" {
		t.Fatalf("nested list missing: %s", mustJSON(t, back.Content[2]))
	}
	if back.Content[3].Attrs["order"] != float64(2) {
		t.Fatalf("ordered list start lost: %v", back.Content[3].Attrs)
	}
	if back.Content[4].Content[0].Text != "raw *not em*" {
		t.Fatalf("code block content parsed: %s", mustJSON(t, back.Content[4]))
	}
	task := back.Content[7]
	if task.Content[0].Attrs["state"] != "DONE" || task.Content[1].Attrs["state"] != "TODO" {
		t.Fatalf("task states wrong: %s", mustJSON(t, task))
	}
	if !strings.HasPrefix(string(got), `{"type":"doc","version":1,"content":[`) {
		t.Fatalf("not an ADF v1 doc: %s", got)
	}
	if strings.Contains(string(got), `"text":""`) {
		t.Fatalf("ADF must not contain empty text nodes: %s", got)
	}
}

func TestEmptyListItemsAreValid(t *testing.T) {
	d := MarkdownToADF("-\n- \n- x")
	for _, item := range d.Content[0].Content {
		if len(item.Content) == 0 || item.Content[0].Type != "paragraph" {
			t.Fatalf("list item must start with a paragraph: %s", mustJSON(t, item))
		}
	}
}
