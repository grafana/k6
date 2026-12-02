package cloudapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
)

var errUnknown = errors.New("an error occurred communicating with k6 Cloud")

// ResponseError represents an error cause by talking to the API
type ResponseError struct {
	Response *http.Response `json:"-"`

	Code        int                 `json:"code"`
	Message     string              `json:"message"`
	FieldErrors map[string][]string `json:"field_errors"`
	Errors      []string            `json:"errors"`
}

func (e ResponseError) Error() string {
	msg := e.Message

	for _, v := range e.Errors {
		// atm: `errors` and `message` could be duplicated
		// TODO: remove condition when the API changes
		if v != msg {
			msg += "\n " + v
		}
	}

	if len(e.FieldErrors) > 0 {
		details := make([]string, 0, len(e.FieldErrors))
		for field, messages := range e.FieldErrors {
			details = append(details, field+": "+strings.Join(messages, ", "))
		}
		msg += "\n " + strings.Join(details, "\n")
	}

	var code string
	switch {
	case e.Code > 0 && e.Response != nil:
		code = fmt.Sprintf("%d/E%d", e.Response.StatusCode, e.Code)
	case e.Response != nil:
		code = fmt.Sprintf("%d", e.Response.StatusCode)
	case e.Code > 0:
		code = fmt.Sprintf("E%d", e.Code)
	}

	if len(code) > 0 {
		msg = fmt.Sprintf("(%s) %s", code, msg)
	}

	return msg
}
