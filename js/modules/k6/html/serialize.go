package html

import (
	neturl "net/url"

	"github.com/PuerkitoBio/goquery"
	"github.com/grafana/sobek"
)

type FormValue struct {
	Name  string
	Value sobek.Value
}

func (s Selection) SerializeArray() []FormValue {
	return s.serializeArray(nil)
}

// SerializeForm includes the first matching submitter in document order alongside the
// other controls. The JavaScript serializeArray method never includes a submitter.
func SerializeForm(form Selection, submitSelector string) []FormValue {
	return form.serializeArray(form.Single(submitSelector).sel)
}

func (s Selection) serializeArray(submitter *goquery.Selection) []FormValue {
	submittableSelector := "input,select,textarea,keygen,button"
	var formElements *goquery.Selection
	if s.sel.Is("form") {
		formElements = s.sel.Find(submittableSelector)
	} else {
		formElements = s.sel.Filter(submittableSelector)
	}

	formElements = formElements.FilterFunction(func(_ int, sel *goquery.Selection) bool {
		name := sel.AttrOr("name", "")
		inputType := sel.AttrOr("type", "")
		// disabled and checked are boolean attributes, so only their presence matters
		_, disabled := sel.Attr("disabled")
		_, checked := sel.Attr("checked")

		if name == "" || disabled {
			return false
		}
		if sel.IsSelection(submitter) {
			return true
		}

		return goquery.NodeName(sel) != ButtonTagName &&
			inputType != "submit" &&
			inputType != "button" &&
			inputType != "reset" &&
			inputType != "image" && // Must not be an image or file
			inputType != "file" &&
			(checked ||
				(inputType != "checkbox" && inputType != "radio")) // Must be checked if it is an checkbox or radio
	})

	result := make([]FormValue, len(formElements.Nodes))
	formElements.Each(func(i int, sel *goquery.Selection) {
		element := Selection{s.rt, sel, s.URL}
		name, _ := sel.Attr("name")
		result[i] = FormValue{Name: name, Value: element.Val()}
	})
	return result
}

func (s Selection) SerializeObject() map[string]sobek.Value {
	formValues := s.SerializeArray()
	result := make(map[string]sobek.Value)
	for i := range formValues {
		formValue := formValues[i]
		result[formValue.Name] = formValue.Value
	}

	return result
}

func (s Selection) Serialize() string {
	formValues := s.SerializeArray()
	urlValues := make(neturl.Values, len(formValues))
	for i := range formValues {
		formValue := formValues[i]
		value := formValue.Value.Export()
		switch v := value.(type) {
		case string:
			urlValues.Set(formValue.Name, v)
		case []string:
			urlValues[formValue.Name] = v
		}
	}
	return urlValues.Encode()
}
