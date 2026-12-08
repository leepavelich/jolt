package jira

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Node is an Atlassian Document Format node.
type Node struct {
	Type    string         `json:"type"`
	Attrs   map[string]any `json:"attrs,omitempty"`
	Content []*Node        `json:"content,omitempty"`
	Text    string         `json:"text,omitempty"`
	Marks   []Mark         `json:"marks,omitempty"`
}

type Mark struct {
	Type  string         `json:"type"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

// Doc is the ADF v1 root node.
type Doc struct {
	Type    string  `json:"type"`
	Version int     `json:"version"`
	Content []*Node `json:"content"`
}

// Nodes that Markdown cannot express are carried through descriptions as an
// HTML comment holding the node's JSON so an edit never silently drops them.
const passthroughPrefix = "<!-- adf:"

var passthroughTypes = map[string]bool{
	"mediaSingle": true, "mediaGroup": true, "media": true, "mediaInline": true,
	"extension": true, "bodiedExtension": true, "inlineExtension": true, "embedCard": true, "blockCard": true,
}

// ADFToMarkdown converts an ADF document (raw JSON) to Markdown. Null, empty
// or plain-string input is handled gracefully.
func ADFToMarkdown(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if s[0] == '"' {
		var str string
		if json.Unmarshal(raw, &str) == nil {
			return str
		}
	}
	var root Node
	if err := json.Unmarshal(raw, &root); err != nil {
		return ""
	}
	return NodeToMarkdown(&root)
}

// NodeToMarkdown renders a parsed ADF node tree.
func NodeToMarkdown(root *Node) string {
	if root.Type != "doc" {
		return strings.TrimSpace(renderBlock(root))
	}
	return strings.TrimSpace(renderBlocks(root.Content, "\n\n"))
}

func renderBlocks(nodes []*Node, sep string) string {
	var parts []string
	for _, n := range nodes {
		if s := renderBlock(n); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, sep)
}

func attrInt(n *Node, key string, def int) int {
	if n.Attrs == nil {
		return def
	}
	switch v := n.Attrs[key].(type) {
	case float64:
		return int(v)
	case int:
		return v
	case string:
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return def
}

func attrStr(attrs map[string]any, key string) string {
	if attrs == nil {
		return ""
	}
	if v, ok := attrs[key].(string); ok {
		return v
	}
	return ""
}

func renderBlock(n *Node) string {
	if passthroughTypes[n.Type] {
		b, _ := json.Marshal(n)
		return passthroughPrefix + string(b) + " -->"
	}
	switch n.Type {
	case "paragraph":
		return escapeLineStarts(renderInline(n.Content, false))
	case "heading":
		level := min(max(attrInt(n, "level", 1), 1), 6)
		return strings.Repeat("#", level) + " " + strings.ReplaceAll(renderInline(n.Content, false), "  \n", " ")
	case "bulletList":
		return renderList(n, func(int) string { return "- " })
	case "orderedList":
		start := attrInt(n, "order", 1)
		return renderList(n, func(i int) string { return strconv.Itoa(start+i) + ". " })
	case "taskList", "decisionList":
		return renderTaskList(n)
	case "codeBlock":
		text := plainText(n.Content)
		fence := "```"
		for strings.Contains(text, fence) {
			fence += "`"
		}
		return fence + attrStr(n.Attrs, "language") + "\n" + text + "\n" + fence
	case "blockquote", "panel":
		return quote(renderBlocks(n.Content, "\n\n"))
	case "rule":
		return "---"
	case "table":
		return renderTable(n)
	case "expand", "nestedExpand":
		body := renderBlocks(n.Content, "\n\n")
		if title := attrStr(n.Attrs, "title"); title != "" {
			return "**" + escapeText(title) + "**\n\n" + body
		}
		return body
	case "listItem", "taskItem", "decisionItem":
		return renderBlocks(n.Content, "\n\n")
	}
	if n.Text != "" || isInline(n.Type) {
		return renderInline([]*Node{n}, false)
	}
	return renderBlocks(n.Content, "\n\n")
}

func isInline(t string) bool {
	switch t {
	case "text", "hardBreak", "mention", "emoji", "inlineCard", "date", "status", "placeholder":
		return true
	}
	return false
}

func quote(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l == "" {
			lines[i] = ">"
		} else {
			lines[i] = "> " + l
		}
	}
	return strings.Join(lines, "\n")
}

func indentRest(s, pad string) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		if lines[i] != "" {
			lines[i] = pad + lines[i]
		}
	}
	return strings.Join(lines, "\n")
}

func renderList(n *Node, marker func(int) string) string {
	items := make([]string, 0, len(n.Content))
	for i, item := range n.Content {
		m := marker(i)
		items = append(items, m+indentRest(renderListItem(item), strings.Repeat(" ", len(m))))
	}
	return strings.Join(items, "\n")
}

// renderListItem keeps lists tight: nested lists follow their paragraph on the
// next line, while consecutive paragraphs keep a blank line between them.
func renderListItem(item *Node) string {
	var b strings.Builder
	var prev *Node
	for _, c := range item.Content {
		s := renderBlock(c)
		if prev != nil {
			if isList(c.Type) {
				b.WriteString("\n")
			} else {
				b.WriteString("\n\n")
			}
		}
		b.WriteString(s)
		prev = c
	}
	return b.String()
}

func isList(t string) bool { return t == "bulletList" || t == "orderedList" || t == "taskList" }

func renderTaskList(n *Node) string {
	var lines []string
	for _, item := range n.Content {
		if item.Type == "taskList" || item.Type == "decisionList" {
			lines = append(lines, "  "+indentRest(renderTaskList(item), "  "))
			continue
		}
		box := "[ ] "
		if item.Type == "decisionItem" {
			box = ""
		} else if attrStr(item.Attrs, "state") == "DONE" {
			box = "[x] "
		}
		lines = append(lines, "- "+box+indentRest(renderInline(item.Content, false), "  "))
	}
	return strings.Join(lines, "\n")
}

func renderTable(n *Node) string {
	var rows [][]string
	for _, row := range n.Content {
		var cells []string
		for _, cell := range row.Content {
			var parts []string
			for _, c := range cell.Content {
				if s := renderBlock(c); s != "" {
					parts = append(parts, s)
				}
			}
			text := strings.Join(parts, " ")
			text = strings.ReplaceAll(text, "  \n", " ")
			text = strings.ReplaceAll(text, "\n", " ")
			cells = append(cells, strings.ReplaceAll(text, "|", `\|`))
		}
		rows = append(rows, cells)
	}
	if len(rows) == 0 {
		return ""
	}
	width := 0
	for _, r := range rows {
		width = max(width, len(r))
	}
	line := func(cells []string) string {
		for len(cells) < width {
			cells = append(cells, "")
		}
		return "| " + strings.Join(cells, " | ") + " |"
	}
	out := []string{line(rows[0])}
	sep := make([]string, width)
	for i := range sep {
		sep[i] = "---"
	}
	out = append(out, line(sep))
	for _, r := range rows[1:] {
		out = append(out, line(r))
	}
	return strings.Join(out, "\n")
}

func plainText(nodes []*Node) string {
	var b strings.Builder
	for _, n := range nodes {
		switch n.Type {
		case "text":
			b.WriteString(n.Text)
		case "hardBreak":
			b.WriteString("\n")
		default:
			b.WriteString(plainText(n.Content))
		}
	}
	return b.String()
}

// mark ordering used for both rendering and parsing so round trips are stable.
var markOrder = map[string]int{"link": 0, "strong": 1, "em": 2, "strike": 3, "code": 4}

func sortMarks(ms []Mark) []Mark {
	out := make([]Mark, 0, len(ms))
	for _, m := range ms {
		if _, ok := markOrder[m.Type]; ok {
			out = append(out, m)
		}
	}
	slices.SortStableFunc(out, func(a, b Mark) int { return markOrder[a.Type] - markOrder[b.Type] })
	return out
}

func marksEqual(a, b []Mark) bool {
	a, b = sortMarks(a), sortMarks(b)
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Type != b[i].Type || attrStr(a[i].Attrs, "href") != attrStr(b[i].Attrs, "href") {
			return false
		}
	}
	return true
}

func mergeText(nodes []*Node) []*Node {
	var out []*Node
	for _, n := range nodes {
		if n.Type == "text" && n.Text == "" {
			continue
		}
		if len(out) > 0 {
			last := out[len(out)-1]
			if n.Type == "text" && last.Type == "text" && marksEqual(last.Marks, n.Marks) {
				merged := *last
				merged.Text += n.Text
				out[len(out)-1] = &merged
				continue
			}
		}
		out = append(out, n)
	}
	return out
}

func renderInline(nodes []*Node, inTable bool) string {
	var b strings.Builder
	for _, n := range mergeText(nodes) {
		switch n.Type {
		case "text":
			b.WriteString(renderText(n))
		case "hardBreak":
			b.WriteString("  \n")
		case "mention":
			name := attrStr(n.Attrs, "text")
			if name == "" {
				name = "@" + attrStr(n.Attrs, "id")
			}
			if !strings.HasPrefix(name, "@") {
				name = "@" + name
			}
			b.WriteString(escapeText(name))
		case "emoji":
			if t := attrStr(n.Attrs, "text"); t != "" {
				b.WriteString(t)
			} else {
				b.WriteString(attrStr(n.Attrs, "shortName"))
			}
		case "inlineCard":
			if u := attrStr(n.Attrs, "url"); u != "" {
				b.WriteString("<" + u + ">")
			}
		case "date":
			if ts, err := strconv.ParseInt(attrStr(n.Attrs, "timestamp"), 10, 64); err == nil {
				b.WriteString(time.UnixMilli(ts).UTC().Format("2006-01-02"))
			}
		case "status":
			b.WriteString(escapeText(attrStr(n.Attrs, "text")))
		case "placeholder":
		default:
			if passthroughTypes[n.Type] {
				buf, _ := json.Marshal(n)
				b.WriteString(passthroughPrefix + string(buf) + " -->")
			} else {
				b.WriteString(renderInline(n.Content, inTable))
			}
		}
	}
	return b.String()
}

func renderText(n *Node) string {
	marks := sortMarks(n.Marks)
	text := n.Text
	if len(marks) == 0 {
		return escapeText(text)
	}
	core := strings.TrimSpace(text)
	if core == "" {
		return escapeText(text)
	}
	lead := text[:strings.Index(text, core)]
	trail := text[len(lead)+len(core):]

	var body string
	isCode := slices.ContainsFunc(marks, func(m Mark) bool { return m.Type == "code" })
	if isCode {
		body = codeSpan(core)
	} else {
		body = escapeText(core)
	}
	var href string
	for i := len(marks) - 1; i >= 0; i-- {
		switch marks[i].Type {
		case "strong":
			body = "**" + body + "**"
		case "em":
			body = "_" + body + "_"
		case "strike":
			body = "~~" + body + "~~"
		case "link":
			href = attrStr(marks[i].Attrs, "href")
		}
	}
	if href != "" {
		body = "[" + body + "](" + escapeURL(href) + ")"
	}
	return escapeText(lead) + body + escapeText(trail)
}

func codeSpan(s string) string {
	ticks := "`"
	for strings.Contains(s, ticks) {
		ticks += "`"
	}
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		return ticks + " " + s + " " + ticks
	}
	return ticks + s + ticks
}

func escapeURL(u string) string {
	return strings.NewReplacer(" ", "%20", "(", "%28", ")", "%29").Replace(u)
}

// escapeText escapes characters that would otherwise start Markdown inline
// syntax. Intraword underscores (snake_case) are left alone.
func escapeText(s string) string {
	var b strings.Builder
	runes := []rune(s)
	for i, r := range runes {
		switch r {
		case '\\', '`', '*', '[', ']', '<', '~':
			b.WriteRune('\\')
		case '_':
			prevWord := i > 0 && isWordRune(runes[i-1])
			nextWord := i+1 < len(runes) && isWordRune(runes[i+1])
			if !(prevWord && nextWord) {
				b.WriteRune('\\')
			}
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

var (
	lineStartRe  = regexp.MustCompile(`^(\s*)(#|>|[-+](\s|$)|=+\s*$|\d+[.)](\s|$)|\|)`)
	orderedStart = regexp.MustCompile(`^(\s*\d+)([.)])`)
)

// escapeLineStarts prevents paragraph lines from being read as block syntax.
func escapeLineStarts(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if !lineStartRe.MatchString(l) {
			continue
		}
		if m := orderedStart.FindStringSubmatchIndex(l); m != nil {
			lines[i] = l[:m[3]] + `\` + l[m[4]:]
			continue
		}
		trimmed := strings.TrimLeft(l, " \t")
		lead := l[:len(l)-len(trimmed)]
		lines[i] = lead + `\` + trimmed
	}
	return strings.Join(lines, "\n")
}

// MarkdownToADF converts Markdown into an ADF v1 document.
func MarkdownToADF(md string) *Doc {
	md = strings.ReplaceAll(md, "\r\n", "\n")
	content := parseBlocks(expandLeadingTabs(strings.Split(md, "\n")))
	if content == nil {
		content = []*Node{}
	}
	return &Doc{Type: "doc", Version: 1, Content: content}
}

// expandLeadingTabs turns indentation tabs into spaces outside code fences.
func expandLeadingTabs(lines []string) []string {
	var fence string
	for i, l := range lines {
		if m := fenceRe.FindStringSubmatch(l); m != nil {
			if fence == "" {
				fence = m[2]
			} else if strings.HasPrefix(strings.TrimSpace(l), fence) {
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		trimmed := strings.TrimLeft(l, " \t")
		lead := l[:len(l)-len(trimmed)]
		lines[i] = strings.ReplaceAll(lead, "\t", "    ") + trimmed
	}
	return lines
}

// MarkdownToADFJSON returns the ADF document as JSON, or JSON null for blank input.
func MarkdownToADFJSON(md string) json.RawMessage {
	if strings.TrimSpace(md) == "" {
		return json.RawMessage("null")
	}
	b, _ := json.Marshal(MarkdownToADF(md))
	return b
}

var (
	fenceRe     = regexp.MustCompile("^( {0,3})(`{3,}|~{3,})\\s*([^`\\s]*)")
	headingRe   = regexp.MustCompile(`^ {0,3}(#{1,6})(?:[ \t]+(.*?))?(?:[ \t]+#+)?[ \t]*$`)
	hrRe        = regexp.MustCompile(`^ {0,3}(?:(?:-[ \t]*){3,}|(?:\*[ \t]*){3,}|(?:_[ \t]*){3,})$`)
	quoteRe     = regexp.MustCompile(`^ {0,3}> ?`)
	listRe      = regexp.MustCompile(`^( *)([-*+]|\d{1,9}[.)])( +|$)(.*)$`)
	tableSepRe  = regexp.MustCompile(`^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$`)
	taskRe      = regexp.MustCompile(`^\[([ xX])\](?:\s+|$)`)
	adfCommentR = regexp.MustCompile(`^\s*<!-- adf:(.*) -->\s*$`)
)

func isBlank(l string) bool { return strings.TrimSpace(l) == "" }

func isTableStart(lines []string, i int) bool {
	return i+1 < len(lines) && strings.Contains(lines[i], "|") && tableSepRe.MatchString(lines[i+1]) && strings.Contains(lines[i+1], "-")
}

// startsBlock reports whether line i begins a block that interrupts a paragraph.
func startsBlock(lines []string, i int) bool {
	l := lines[i]
	if fenceRe.MatchString(l) || headingRe.MatchString(l) || hrRe.MatchString(l) || quoteRe.MatchString(l) ||
		adfCommentR.MatchString(l) || isTableStart(lines, i) {
		return true
	}
	if m := listRe.FindStringSubmatch(l); m != nil && m[4] != "" {
		if len(m[2]) == 1 && strings.ContainsAny(m[2], "-*+") {
			return true
		}
		return strings.HasPrefix(m[2], "1") && len(m[2]) == 2
	}
	return false
}

func parseBlocks(lines []string) []*Node {
	var out []*Node
	for i := 0; i < len(lines); {
		l := lines[i]
		switch {
		case isBlank(l):
			i++
		case adfCommentR.MatchString(l):
			var n Node
			if json.Unmarshal([]byte(adfCommentR.FindStringSubmatch(l)[1]), &n) == nil && n.Type != "" {
				out = append(out, &n)
			}
			i++
		case fenceRe.MatchString(l):
			m := fenceRe.FindStringSubmatch(l)
			indent, fence, lang := len(m[1]), m[2], m[3]
			var body []string
			i++
			for i < len(lines) {
				t := strings.TrimLeft(lines[i], " ")
				if strings.HasPrefix(t, fence[:1]) && strings.TrimRight(t, " ") == strings.Repeat(fence[:1], len(strings.TrimRight(t, " "))) &&
					len(strings.TrimRight(t, " ")) >= len(fence) && len(lines[i])-len(t) <= 3 {
					i++
					break
				}
				line := lines[i]
				for k := 0; k < indent && strings.HasPrefix(line, " "); k++ {
					line = line[1:]
				}
				body = append(body, line)
				i++
			}
			node := &Node{Type: "codeBlock"}
			if lang != "" {
				node.Attrs = map[string]any{"language": lang}
			}
			if text := strings.Join(body, "\n"); text != "" {
				node.Content = []*Node{{Type: "text", Text: text}}
			}
			out = append(out, node)
		case headingRe.MatchString(l) && !hrRe.MatchString(l):
			m := headingRe.FindStringSubmatch(l)
			out = append(out, &Node{Type: "heading", Attrs: map[string]any{"level": len(m[1])}, Content: parseInline(m[2], nil)})
			i++
		case hrRe.MatchString(l):
			out = append(out, &Node{Type: "rule"})
			i++
		case quoteRe.MatchString(l):
			var inner []string
			for i < len(lines) && quoteRe.MatchString(lines[i]) {
				inner = append(inner, quoteRe.ReplaceAllString(lines[i], ""))
				i++
			}
			children := quoteChildren(parseBlocks(inner))
			if len(children) == 0 {
				children = []*Node{{Type: "paragraph"}}
			}
			out = append(out, &Node{Type: "blockquote", Content: children})
		case isTableStart(lines, i):
			var rows []string
			rows = append(rows, lines[i])
			i += 2
			for i < len(lines) && !isBlank(lines[i]) && strings.Contains(lines[i], "|") {
				rows = append(rows, lines[i])
				i++
			}
			out = append(out, parseTable(rows))
		case listRe.MatchString(l):
			var node *Node
			node, i = parseList(lines, i)
			out = append(out, node)
		default:
			var para []string
			for i < len(lines) && !isBlank(lines[i]) && (len(para) == 0 || !startsBlock(lines, i)) {
				para = append(para, strings.TrimLeft(lines[i], " "))
				i++
			}
			if inl := parseInline(strings.Join(para, "\n"), nil); len(inl) > 0 {
				out = append(out, &Node{Type: "paragraph", Content: inl})
			}
		}
	}
	return out
}

// quoteChildren keeps only node types ADF allows inside a blockquote.
func quoteChildren(nodes []*Node) []*Node {
	var out []*Node
	for _, n := range nodes {
		switch n.Type {
		case "paragraph", "bulletList", "orderedList", "codeBlock", "mediaSingle", "mediaGroup":
			out = append(out, n)
		case "heading":
			out = append(out, &Node{Type: "paragraph", Content: []*Node{{Type: "text", Text: plainText(n.Content), Marks: []Mark{{Type: "strong"}}}}})
		case "blockquote":
			out = append(out, quoteChildren(n.Content)...)
		}
	}
	return out
}

// itemChildren keeps only node types ADF allows inside a list item, which must
// start with a paragraph.
func itemChildren(nodes []*Node) []*Node {
	var out []*Node
	for _, n := range nodes {
		switch n.Type {
		case "paragraph", "bulletList", "orderedList", "codeBlock", "mediaSingle", "taskList":
			out = append(out, n)
		case "heading":
			out = append(out, &Node{Type: "paragraph", Content: n.Content})
		case "blockquote":
			out = append(out, itemChildren(n.Content)...)
		}
	}
	if len(out) == 0 || isList(out[0].Type) {
		out = append([]*Node{{Type: "paragraph"}}, out...)
	}
	return out
}

func listKind(marker string) string {
	if strings.ContainsAny(marker[len(marker)-1:], ".)") {
		return "orderedList"
	}
	return "bulletList"
}

func leadingSpaces(s string) int { return len(s) - len(strings.TrimLeft(s, " ")) }

func parseList(lines []string, i int) (*Node, int) {
	first := listRe.FindStringSubmatch(lines[i])
	baseIndent := len(first[1])
	kind := listKind(first[2])
	list := &Node{Type: kind}
	if kind == "orderedList" {
		if n, _ := strconv.Atoi(first[2][:len(first[2])-1]); n != 1 {
			list.Attrs = map[string]any{"order": n}
		}
	}
	var items []rawItem
	for i < len(lines) {
		m := listRe.FindStringSubmatch(lines[i])
		if m == nil || len(m[1]) > baseIndent+1 || len(m[1]) < baseIndent || listKind(m[2]) != kind {
			break
		}
		spaces := len(m[3])
		if spaces > 4 || spaces == 0 {
			spaces = 1
		}
		contentCol := len(m[1]) + len(m[2]) + spaces
		item := rawItem{lines: []string{m[4]}}
		i++
		for i < len(lines) {
			l := lines[i]
			if isBlank(l) {
				j := i + 1
				for j < len(lines) && isBlank(lines[j]) {
					j++
				}
				if j < len(lines) && leadingSpaces(lines[j]) >= contentCol {
					item.lines = append(item.lines, "")
					i = j
					continue
				}
				break
			}
			ind := leadingSpaces(l)
			isMarker := listRe.MatchString(l)
			switch {
			case isMarker && ind <= baseIndent+1:
			case ind >= contentCol:
				item.lines = append(item.lines, l[contentCol:])
				i++
				continue
			case isMarker:
				item.lines = append(item.lines, l[ind:])
				i++
				continue
			case !startsBlock(lines, i):
				item.lines = append(item.lines, strings.TrimLeft(l, " "))
				i++
				continue
			}
			break
		}
		items = append(items, item)
		if i < len(lines) && isBlank(lines[i]) {
			j := i
			for j < len(lines) && isBlank(lines[j]) {
				j++
			}
			if j < len(lines) {
				if nm := listRe.FindStringSubmatch(lines[j]); nm != nil && len(nm[1]) >= baseIndent && len(nm[1]) <= baseIndent+1 && listKind(nm[2]) == kind {
					i = j
					continue
				}
			}
			break
		}
	}

	if kind == "bulletList" {
		if task := asTaskList(items); task != nil {
			return task, i
		}
	}
	for _, it := range items {
		list.Content = append(list.Content, &Node{Type: "listItem", Content: itemChildren(parseBlocks(it.lines))})
	}
	return list, i
}

var taskCounter int

type rawItem struct{ lines []string }

func asTaskList(items []rawItem) *Node {
	for _, it := range items {
		if !taskRe.MatchString(it.lines[0]) {
			return nil
		}
		for _, l := range it.lines[1:] {
			if !isBlank(l) && !taskRe.MatchString(strings.TrimLeft(strings.TrimLeft(strings.TrimSpace(l), "-*+"), " ")) {
				return nil
			}
		}
	}
	list := &Node{Type: "taskList", Attrs: map[string]any{"localId": localID()}}
	for _, it := range items {
		m := taskRe.FindStringSubmatch(it.lines[0])
		state := "TODO"
		if m[1] != " " {
			state = "DONE"
		}
		text := it.lines[0][len(m[0]):]
		list.Content = append(list.Content, &Node{Type: "taskItem", Attrs: map[string]any{"localId": localID(), "state": state}, Content: parseInline(text, nil)})
		if len(it.lines) > 1 {
			for _, n := range parseBlocks(it.lines[1:]) {
				if n.Type == "taskList" {
					list.Content = append(list.Content, n)
				}
			}
		}
	}
	return list
}

func localID() string {
	taskCounter++
	return fmt.Sprintf("jolt-%d-%d", time.Now().UnixNano(), taskCounter)
}

func splitRow(row string) []string {
	row = strings.TrimSpace(row)
	row = strings.TrimPrefix(row, "|")
	if strings.HasSuffix(row, "|") && !strings.HasSuffix(row, `\|`) {
		row = row[:len(row)-1]
	}
	var cells []string
	var cur strings.Builder
	for i := 0; i < len(row); i++ {
		if row[i] == '\\' && i+1 < len(row) && row[i+1] == '|' {
			cur.WriteByte('|')
			i++
			continue
		}
		if row[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			continue
		}
		cur.WriteByte(row[i])
	}
	return append(cells, strings.TrimSpace(cur.String()))
}

func parseTable(rows []string) *Node {
	header := splitRow(rows[0])
	table := &Node{Type: "table", Attrs: map[string]any{"isNumberColumnEnabled": false, "layout": "default"}}
	for r, row := range rows {
		cells := splitRow(row)
		for len(cells) < len(header) {
			cells = append(cells, "")
		}
		cells = cells[:len(header)]
		cellType := "tableCell"
		if r == 0 {
			cellType = "tableHeader"
		}
		tr := &Node{Type: "tableRow"}
		for _, c := range cells {
			para := &Node{Type: "paragraph", Content: parseInline(c, nil)}
			tr.Content = append(tr.Content, &Node{Type: cellType, Attrs: map[string]any{}, Content: []*Node{para}})
		}
		table.Content = append(table.Content, tr)
	}
	return table
}

// inline parsing

type inlineParser struct {
	out []*Node
	buf strings.Builder
}

func (p *inlineParser) flush(marks []Mark) {
	if p.buf.Len() == 0 {
		return
	}
	p.out = append(p.out, &Node{Type: "text", Text: p.buf.String(), Marks: cloneMarks(marks)})
	p.buf.Reset()
}

func cloneMarks(ms []Mark) []Mark {
	if len(ms) == 0 {
		return nil
	}
	return sortMarks(slices.Clone(ms))
}

func withMark(ms []Mark, m Mark) []Mark {
	for _, x := range ms {
		if x.Type == m.Type {
			return ms
		}
	}
	return append(slices.Clone(ms), m)
}

func hasMark(ms []Mark, t string) bool {
	return slices.ContainsFunc(ms, func(m Mark) bool { return m.Type == t })
}

const asciiPunct = "!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~"

var bareURLRe = regexp.MustCompile(`^https?://[^\s<>()\[\]]*[^\s<>()\[\].,;:!?'"*_~]`)

func parseInline(s string, marks []Mark) []*Node {
	p := &inlineParser{}
	p.parse(s, marks)
	nodes := mergeText(p.out)
	// Trim whitespace that would produce leading/trailing spaces in a block.
	return nodes
}

func (p *inlineParser) parse(s string, marks []Mark) {
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s) && s[i+1] == '\n':
			p.flush(marks)
			p.out = append(p.out, &Node{Type: "hardBreak"})
			i += 2
			continue
		case c == '\\' && i+1 < len(s) && strings.IndexByte(asciiPunct, s[i+1]) >= 0:
			p.buf.WriteByte(s[i+1])
			i += 2
			continue
		case c == '\n':
			text := strings.TrimRight(p.buf.String(), " ")
			p.buf.Reset()
			p.buf.WriteString(text)
			p.flush(marks)
			p.out = append(p.out, &Node{Type: "hardBreak"})
			i++
			for i < len(s) && s[i] == ' ' {
				i++
			}
			continue
		case c == '`':
			n := runLen(s, i, '`')
			if end := findBacktickClose(s, i+n, n); end >= 0 {
				code := s[i+n : end]
				code = strings.ReplaceAll(code, "\n", " ")
				if len(code) >= 2 && code[0] == ' ' && code[len(code)-1] == ' ' && strings.TrimSpace(code) != "" {
					code = code[1 : len(code)-1]
				}
				p.flush(marks)
				codeMarks := []Mark{{Type: "code"}}
				for _, m := range marks {
					if m.Type == "link" {
						codeMarks = append(codeMarks, m)
					}
				}
				if code != "" {
					p.out = append(p.out, &Node{Type: "text", Text: code, Marks: sortMarks(codeMarks)})
				}
				i = end + n
				continue
			}
			p.buf.WriteString(s[i : i+n])
			i += n
			continue
		case c == '*' || c == '_' || (c == '~' && i+1 < len(s) && s[i+1] == '~'):
			if next, ok := p.tryEmphasis(s, i, marks); ok {
				i = next
				continue
			}
			n := runLen(s, i, c)
			p.buf.WriteString(s[i : i+n])
			i += n
			continue
		case c == '!' && i+1 < len(s) && s[i+1] == '[':
			if text, href, end, ok := parseLink(s, i+1); ok {
				p.flush(marks)
				if text == "" {
					text = href
				}
				p.parse(text, withMark(marks, Mark{Type: "link", Attrs: map[string]any{"href": href}}))
				i = end
				continue
			}
		case c == '[':
			if text, href, end, ok := parseLink(s, i); ok && !hasMark(marks, "link") {
				p.flush(marks)
				p.parse(text, withMark(marks, Mark{Type: "link", Attrs: map[string]any{"href": href}}))
				i = end
				continue
			}
		case c == '<':
			if end := strings.IndexByte(s[i:], '>'); end > 0 {
				inner := s[i+1 : i+end]
				if (strings.HasPrefix(inner, "http://") || strings.HasPrefix(inner, "https://")) && !strings.ContainsAny(inner, " <") {
					p.flush(marks)
					p.out = append(p.out, &Node{Type: "inlineCard", Attrs: map[string]any{"url": inner}})
					i += end + 1
					continue
				}
			}
		case c == 'h' && !hasMark(marks, "link") && (i == 0 || !isWordByte(s[i-1])):
			if loc := bareURLRe.FindString(s[i:]); loc != "" {
				p.flush(marks)
				p.out = append(p.out, &Node{Type: "text", Text: loc, Marks: cloneMarks(withMark(marks, Mark{Type: "link", Attrs: map[string]any{"href": loc}}))})
				i += len(loc)
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(s[i:])
		p.buf.WriteString(s[i : i+size])
		i += size
	}
	p.flush(marks)
}

func isWordByte(b byte) bool {
	return b >= 0x80 || unicode.IsLetter(rune(b)) || unicode.IsDigit(rune(b))
}

func runLen(s string, i int, c byte) int {
	n := 0
	for i+n < len(s) && s[i+n] == c {
		n++
	}
	return n
}

func findBacktickClose(s string, from, n int) int {
	for i := from; i < len(s); {
		if s[i] == '`' {
			r := runLen(s, i, '`')
			if r == n {
				return i
			}
			i += r
			continue
		}
		i++
	}
	return -1
}

// tryEmphasis handles **strong**, __strong__, *em*, _em_, ~~strike~~ and
// ***strong em***.
func (p *inlineParser) tryEmphasis(s string, i int, marks []Mark) (int, bool) {
	c := s[i]
	run := runLen(s, i, c)
	type option struct {
		delim string
		add   []string
	}
	var opts []option
	switch {
	case c == '~':
		if run >= 2 {
			opts = append(opts, option{"~~", []string{"strike"}})
		}
	default:
		if run >= 3 {
			opts = append(opts, option{strings.Repeat(string(c), 3), []string{"strong", "em"}})
		}
		if run >= 2 {
			opts = append(opts, option{strings.Repeat(string(c), 2), []string{"strong"}})
		}
		opts = append(opts, option{string(c), []string{"em"}})
	}
	for _, o := range opts {
		start := i + len(o.delim)
		if start >= len(s) || s[start] == ' ' || s[start] == '\n' {
			continue
		}
		if c == '_' && i > 0 && isWordByte(s[i-1]) {
			return 0, false
		}
		end := findDelimClose(s, start, o.delim)
		if end < 0 {
			continue
		}
		p.flush(marks)
		inner := marks
		for _, t := range o.add {
			inner = withMark(inner, Mark{Type: t})
		}
		p.parse(s[start:end], inner)
		return end + len(o.delim), true
	}
	return 0, false
}

// findDelimClose finds a closing delimiter preceded by non-space, skipping
// escapes and code spans, and not part of a longer run of the same character.
func findDelimClose(s string, from int, delim string) int {
	c := delim[0]
	for i := from; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
			continue
		case '`':
			n := runLen(s, i, '`')
			if end := findBacktickClose(s, i+n, n); end >= 0 {
				i = end + n - 1
				continue
			}
			i += n - 1
			continue
		}
		if s[i] != c || !strings.HasPrefix(s[i:], delim) || i == from {
			continue
		}
		run := runLen(s, i, c)
		switch {
		case s[i-1] == ' ' || s[i-1] == '\n':
		case c == '_' && i+run < len(s) && isWordByte(s[i+run]):
		case run == len(delim):
			return i
		case run > len(delim) && !(len(delim) == 1 && run == 2):
			// e.g. "**a *b***": the inner delimiter closes first, so the
			// outer one is the tail of the run.
			return i + run - len(delim)
		}
		i += run - 1
	}
	return -1
}

// parseLink parses [text](url) starting at s[i] == '['.
func parseLink(s string, i int) (text, href string, end int, ok bool) {
	depth := 0
	j := i
	for ; j < len(s); j++ {
		switch s[j] {
		case '\\':
			j++
			continue
		case '`':
			n := runLen(s, j, '`')
			if e := findBacktickClose(s, j+n, n); e >= 0 {
				j = e + n - 1
				continue
			}
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth == 0 {
			break
		}
	}
	if j >= len(s) || j+1 >= len(s) || s[j+1] != '(' {
		return "", "", 0, false
	}
	text = s[i+1 : j]
	k := j + 2
	pdepth := 1
	for ; k < len(s); k++ {
		if s[k] == '\\' {
			k++
			continue
		}
		if s[k] == '(' {
			pdepth++
		}
		if s[k] == ')' {
			pdepth--
			if pdepth == 0 {
				break
			}
		}
		if s[k] == '\n' {
			return "", "", 0, false
		}
	}
	if k >= len(s) {
		return "", "", 0, false
	}
	href = strings.TrimSpace(s[j+2 : k])
	if sp := strings.IndexAny(href, " \t"); sp > 0 && !strings.HasPrefix(href, "<") {
		href = href[:sp] // drop an optional "title"
	}
	href = strings.TrimSuffix(strings.TrimPrefix(href, "<"), ">")
	if href == "" {
		return "", "", 0, false
	}
	return text, href, k + 1, true
}
