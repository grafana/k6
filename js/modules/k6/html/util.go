package html

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/grafana/sobek"
	"github.com/serenize/snaker"
	gohtml "golang.org/x/net/html"
)

func attrToProperty(s string) string {
	if before, after, ok := strings.Cut(s, "-"); ok {
		return before + snaker.SnakeToCamel(strings.ReplaceAll(after, "-", "_"))
	}
	return s
}

func propertyToAttr(attrName string) string {
	return strings.ReplaceAll(snaker.CamelToSnake(attrName), "_", "-")
}

func namespaceURI(prefix string) string {
	switch prefix {
	case "svg":
		return "http://www.w3.org/2000/svg"
	case "math":
		return "http://www.w3.org/1998/Math/MathML"
	default:
		return "http://www.w3.org/1999/xhtml"
	}
}

func valueOrHTML(s *goquery.Selection) string {
	if val, exists := s.Attr("value"); exists {
		return val
	}

	if val, err := s.Html(); err == nil {
		return val
	}

	return ""
}

// optionValue returns the value of the first option in s: its value attribute
// when present, otherwise its text, without any script content, with ASCII
// whitespace stripped and collapsed, as browsers do.
func optionValue(s *goquery.Selection) string {
	s = s.First()
	if val, exists := s.Attr("value"); exists {
		return val
	}

	if s.Find("script").Length() > 0 {
		s = s.Clone()
		s.Find("script").Remove()
	}

	return strings.Join(strings.FieldsFunc(s.Text(), isASCIIWhitespace), " ")
}

func isASCIIWhitespace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\f', '\r':
		return true
	default:
		return false
	}
}

func getHTMLAttr(node *gohtml.Node, name string) *gohtml.Attribute {
	for i := 0; i < len(node.Attr); i++ {
		if node.Attr[i].Key == name {
			return &node.Attr[i]
		}
	}

	return nil
}

func elemList(s Selection) (items []sobek.Value) {
	items = make([]sobek.Value, s.Size())
	for i := 0; i < s.Size(); i++ {
		items[i] = selToElement(s.Eq(i))
	}
	return items
}

func nodeToElement(e Element, node *gohtml.Node) sobek.Value {
	// Goquery does not expose a way to build a goquery.Selection with an arbitrary html.Node.
	// Workaround by adding a node to an empty Selection
	emptySel := e.sel.emptySelection()
	emptySel.sel.Nodes = append(emptySel.sel.Nodes, node)

	return selToElement(emptySel)
}

// Try to read numeric values in data- attributes.
// Return numeric value when the representation is unchanged by conversion to float and back.
// Other potentially numeric values (ie "101.00" "1E02") remain as strings.
func toNumeric(val string) (float64, bool) {
	if fltVal, err := strconv.ParseFloat(val, 64); err != nil {
		return 0, false
	} else if repr := strconv.FormatFloat(fltVal, 'f', -1, 64); repr == val {
		return fltVal, true
	}
	return 0, false
}

func convertDataAttrVal(val string) any {
	if len(val) == 0 {
		return sobek.Undefined()
	}

	if val[0] == '{' || val[0] == '[' {
		var subdata any

		err := json.Unmarshal([]byte(val), &subdata)
		if err == nil {
			return subdata
		}
		return val
	}

	switch val {
	case "true":
		return true

	case "false":
		return false

	case "null":
		return sobek.Undefined()

	case "undefined":
		return sobek.Undefined()

	default:
		if fltVal, isOk := toNumeric(val); isOk {
			return fltVal
		}
		return val
	}
}
