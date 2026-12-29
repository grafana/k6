package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/grafana/sobek"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/common"
	k6common "go.k6.io/k6/v2/js/common"
)

// mapLocator API to the JS module.
//
//nolint:gocognit,funlen,cyclop
func mapLocator(vu moduleVU, lo *common.Locator) mapping {
	rt := vu.Runtime()
	maps := mapping{
		"__locator": lo,
		"all": passiveCall(func() *sobek.Promise {
			return promise(vu, func() (any, error) {
				all, err := lo.All()
				if err != nil {
					return nil, err
				}

				res := make([]mapping, len(all))
				for i, el := range all {
					res[i] = mapLocator(vu, el)
				}
				return res, nil
			})
		}),
		"boundingBox": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			popts := common.NewFrameBaseOptions(lo.Timeout())
			if err := parseFrameBaseOptions(popts, rt, opts); err != nil {
				return nil, fmt.Errorf("parsing locator bounding box options: %w", err)
			}
			return promise(vu, func() (any, error) {
				box, err := lo.BoundingBox(popts)
				// We want to avoid errors when an element is not visible or detached and instead
				// opt to return a nil rectangle -- this matches Playwright's behaviour.
				if errors.Is(err, common.ErrElementNotVisible) || errors.Is(err, common.ErrElementNotAttachedToDOM) {
					return nil, nil //nolint:nilnil // Absence maps to JavaScript null.
				}
				return box, err
			}), nil
		}),
		"clear": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameFillOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing clear options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Clear(copts) //nolint:wrapcheck
			}), nil
		}),
		"click": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			popts, err := parseFrameClickOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, err
			}

			return promise(vu, func() (any, error) {
				return nil, lo.Click(popts) //nolint:wrapcheck
			}), nil
		}),
		"contentFrame": passiveCall(func() *sobek.Object {
			ml := mapFrameLocator(vu, lo.ContentFrame())
			return rt.ToValue(ml).ToObject(rt)
		}),
		"count": passiveCall(func() *sobek.Promise {
			return promise(vu, func() (any, error) {
				return lo.Count() //nolint:wrapcheck
			})
		}),
		"dblclick": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameDblclickOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing double click options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Dblclick(copts) //nolint:wrapcheck
			}), nil
		}),
		"evaluate": networkCall(func(pageFunc sobek.Value, gargs ...sobek.Value) (*sobek.Promise, error) {
			if sobekEmptyString(pageFunc) {
				return nil, fmt.Errorf("evaluate requires a page function")
			}
			funcString := pageFunc.String()
			gopts := exportArgs(gargs)
			return promise(vu, func() (any, error) {
				return lo.Evaluate(funcString, gopts...)
			}), nil
		}),
		"evaluateHandle": networkCall(func(pageFunc sobek.Value, gargs ...sobek.Value) (*sobek.Promise, error) {
			if sobekEmptyString(pageFunc) {
				return nil, fmt.Errorf("evaluateHandle requires a page function")
			}
			funcString := pageFunc.String()
			gopts := exportArgs(gargs)
			return promise(vu, func() (any, error) {
				jsh, err := lo.EvaluateHandle(funcString, gopts...)
				if err != nil {
					return nil, err //nolint:wrapcheck
				}
				return mapJSHandle(vu, jsh), nil
			}), nil
		}),
		"setChecked": networkCall(func(checked bool, opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameCheckOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing set checked options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.SetChecked(checked, copts) //nolint:wrapcheck
			}), nil
		}),
		"check": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameCheckOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing check options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Check(copts) //nolint:wrapcheck
			}), nil
		}),
		"uncheck": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameUncheckOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing uncheck options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Uncheck(copts) //nolint:wrapcheck
			}), nil
		}),
		"isChecked": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameIsCheckedOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing is checked options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.IsChecked(copts) //nolint:wrapcheck
			}), nil
		}),
		"isEditable": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameIsEditableOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing is editable options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.IsEditable(copts) //nolint:wrapcheck
			}), nil
		}),
		"isEnabled": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameIsEnabledOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing is enabled options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.IsEnabled(copts) //nolint:wrapcheck
			}), nil
		}),
		"isDisabled": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameIsDisabledOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing is disabled options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.IsDisabled(copts) //nolint:wrapcheck
			}), nil
		}),
		"isInViewport": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameIsInViewportOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing is in viewport options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.IsInViewport(copts) //nolint:wrapcheck
			}), nil
		}),
		"isVisible": passiveCall(func() *sobek.Promise {
			return promise(vu, func() (any, error) {
				return lo.IsVisible() //nolint:wrapcheck
			})
		}),
		"isHidden": passiveCall(func() *sobek.Promise {
			return promise(vu, func() (any, error) {
				return lo.IsHidden() //nolint:wrapcheck
			})
		}),
		"fill": networkCall(func(value string, opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameFillOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing fill options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Fill(value, copts) //nolint:wrapcheck
			}), nil
		}),
		"filter": passiveCall(func(opts sobek.Value) mapping {
			return mapLocator(vu, lo.Filter(&common.LocatorFilterOptions{
				LocatorOptions: parseLocatorOptions(rt, opts),
			}))
		}),
		"first": passiveCall(func() *sobek.Object {
			ml := mapLocator(vu, lo.First())
			return rt.ToValue(ml).ToObject(rt)
		}),
		"focus": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts := common.NewFrameBaseOptions(lo.Timeout())
			if err := parseFrameBaseOptions(copts, rt, opts); err != nil {
				return nil, fmt.Errorf("parsing focus options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Focus(copts) //nolint:wrapcheck
			}), nil
		}),
		"getAttribute": passiveCall(func(name string, opts sobek.Value) (*sobek.Promise, error) {
			copts := common.NewFrameBaseOptions(lo.Timeout())
			if err := parseFrameBaseOptions(copts, rt, opts); err != nil {
				return nil, fmt.Errorf("parsing get attribute options: %w", err)
			}
			return promise(vu, func() (any, error) {
				s, ok, err := lo.GetAttribute(name, copts)
				if err != nil {
					return nil, err //nolint:wrapcheck
				}
				if !ok {
					return nil, nil //nolint:nilnil // Absence maps to JavaScript null.
				}
				return s, nil
			}), nil
		}),
		"getByAltText": passiveCall(func(alt sobek.Value, opts sobek.Value) (*sobek.Object, error) {
			if k6common.IsNullish(alt) {
				return nil, errors.New("missing required argument 'altText'")
			}
			palt, popts := parseGetByBaseOptions(vu.Context(), alt, false, opts)

			ml := mapLocator(vu, lo.GetByAltText(palt, popts))
			return rt.ToValue(ml).ToObject(rt), nil
		}),
		"getByLabel": passiveCall(func(label sobek.Value, opts sobek.Value) (*sobek.Object, error) {
			if k6common.IsNullish(label) {
				return nil, errors.New("missing required argument 'label'")
			}
			plabel, popts := parseGetByBaseOptions(vu.Context(), label, true, opts)

			ml := mapLocator(vu, lo.GetByLabel(plabel, popts))
			return rt.ToValue(ml).ToObject(rt), nil
		}),
		"getByPlaceholder": passiveCall(func(placeholder sobek.Value, opts sobek.Value) (*sobek.Object, error) {
			if k6common.IsNullish(placeholder) {
				return nil, errors.New("missing required argument 'placeholder'")
			}
			pplaceholder, popts := parseGetByBaseOptions(vu.Context(), placeholder, false, opts)

			ml := mapLocator(vu, lo.GetByPlaceholder(pplaceholder, popts))
			return rt.ToValue(ml).ToObject(rt), nil
		}),
		"getByRole": passiveCall(func(role sobek.Value, opts sobek.Value) (*sobek.Object, error) {
			if k6common.IsNullish(role) {
				return nil, errors.New("missing required argument 'role'")
			}
			popts := parseGetByRoleOptions(vu.Context(), opts)

			ml := mapLocator(vu, lo.GetByRole(role.String(), popts))
			return rt.ToValue(ml).ToObject(rt), nil
		}),
		"getByTestId": passiveCall(func(testID sobek.Value) (*sobek.Object, error) {
			if k6common.IsNullish(testID) {
				return nil, errors.New("missing required argument 'testId'")
			}
			ptestID := parseStringOrRegex(testID, false)

			ml := mapLocator(vu, lo.GetByTestID(ptestID))
			return rt.ToValue(ml).ToObject(rt), nil
		}),
		"getByText": passiveCall(func(text sobek.Value, opts sobek.Value) (*sobek.Object, error) {
			if k6common.IsNullish(text) {
				return nil, errors.New("missing required argument 'text'")
			}
			ptext, popts := parseGetByBaseOptions(vu.Context(), text, true, opts)

			ml := mapLocator(vu, lo.GetByText(ptext, popts))
			return rt.ToValue(ml).ToObject(rt), nil
		}),
		"getByTitle": passiveCall(func(title sobek.Value, opts sobek.Value) (*sobek.Object, error) {
			if k6common.IsNullish(title) {
				return nil, errors.New("missing required argument 'title'")
			}
			ptitle, popts := parseGetByBaseOptions(vu.Context(), title, false, opts)

			ml := mapLocator(vu, lo.GetByTitle(ptitle, popts))
			return rt.ToValue(ml).ToObject(rt), nil
		}),
		"listSelectors": passiveCall(func(opts sobek.Value) *sobek.Promise {
			lopts := parseListSelectorsOptions(rt, opts)
			return listSelectorsPromise(vu, func() ([]common.ListSelectorsEntry, error) {
				return lo.ListSelectors(lopts) //nolint:wrapcheck
			})
		}),
		"locator": passiveCall(func(selector string, opts sobek.Value) mapping {
			return mapLocator(vu, lo.Locator(selector, parseLocatorOptions(rt, opts)))
		}),
		"frameLocator": passiveCall(func(selector string) *sobek.Object {
			mfl := mapFrameLocator(vu, lo.FrameLocator(selector))
			return rt.ToValue(mfl).ToObject(rt)
		}),
		"innerHTML": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameInnerHTMLOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing inner HTML options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.InnerHTML(copts) //nolint:wrapcheck
			}), nil
		}),
		"innerText": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameInnerTextOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing inner text options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.InnerText(copts) //nolint:wrapcheck
			}), nil
		}),
		"last": passiveCall(func() *sobek.Object {
			ml := mapLocator(vu, lo.Last())
			return rt.ToValue(ml).ToObject(rt)
		}),
		"nth": passiveCall(func(nth int) *sobek.Object {
			ml := mapLocator(vu, lo.Nth(nth))
			return rt.ToValue(ml).ToObject(rt)
		}),
		"or": passiveCall(func(locatorObj sobek.Value) (mapping, error) {
			if k6common.IsNullish(locatorObj) {
				return nil, errors.New("locator is required")
			}

			obj := locatorObj.ToObject(rt)
			innerLocVal := obj.Get("__locator")
			if k6common.IsNullish(innerLocVal) {
				return nil, errors.New("internal locator is missing")
			}
			innerLoc, ok := innerLocVal.Export().(*common.Locator)
			if !ok {
				return nil, errors.New("internal locator has invalid type")
			}

			newLoc, err := lo.Or(innerLoc)
			if err != nil {
				return nil, err
			}
			return mapLocator(vu, newLoc), nil
		}),
		"textContent": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameTextContentOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing text content options: %w", err)
			}
			return promise(vu, func() (any, error) {
				s, ok, err := lo.TextContent(copts)
				if err != nil {
					return nil, err //nolint:wrapcheck
				}
				if !ok {
					return nil, nil //nolint:nilnil // Absence maps to JavaScript null.
				}
				return s, nil
			}), nil
		}),
		"inputValue": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameInputValueOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing input value options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.InputValue(copts) //nolint:wrapcheck
			}), nil
		}),
		"selectOption": networkCall(func(values sobek.Value, opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameSelectOptionOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing select option options: %w", err)
			}
			convValues, err := ConvertSelectOptionValues(vu.Runtime(), values)
			if err != nil {
				return nil, fmt.Errorf("parsing select option values: %w", err)
			}
			return promise(vu, func() (any, error) {
				return lo.SelectOption(convValues, copts) //nolint:wrapcheck
			}), nil
		}),
		"setInputFiles": networkCall(func(files sobek.Value, opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameSetInputFilesOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing setInputFiles options: %w", err)
			}
			pfiles := new(common.Files)
			if err := pfiles.Parse(vu.Context(), files); err != nil {
				return nil, fmt.Errorf("parsing setInputFiles parameter: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.SetInputFiles(pfiles, copts) //nolint:wrapcheck
			}), nil
		}),
		"press": networkCall(func(key string, opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFramePressOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing press options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Press(key, copts) //nolint:wrapcheck
			}), nil
		}),

		"pressSequentially": networkCall(func(text string, opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameTypeOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing locator press sequentially options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.PressSequentially(text, copts) //nolint:wrapcheck
			}), nil
		}),

		"type": networkCall(func(text string, opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameTypeOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing type options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Type(text, copts) //nolint:wrapcheck
			}), nil
		}),
		"hover": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameHoverOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing hover options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Hover(copts) //nolint:wrapcheck
			}), nil
		}),
		"tap": networkCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameTapOptions(rt, opts, lo.DefaultTimeout())
			if err != nil {
				return nil, fmt.Errorf("parsing locator tap options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.Tap(copts) //nolint:wrapcheck
			}), nil
		}),
		"dispatchEvent": networkCall(func(typ string, eventInit, opts sobek.Value) (*sobek.Promise, error) {
			popts, err := parseFrameDispatchEventOptions(rt, opts, lo.DefaultTimeout())
			if err != nil {
				return nil, fmt.Errorf("parsing locator dispatch event options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.DispatchEvent(typ, exportArg(eventInit), popts) //nolint:wrapcheck
			}), nil
		}),
		"waitFor": passiveCall(func(opts sobek.Value) (*sobek.Promise, error) {
			copts, err := parseFrameWaitForSelectorOptions(rt, opts, lo.Timeout())
			if err != nil {
				return nil, fmt.Errorf("parsing wait for options: %w", err)
			}
			return promise(vu, func() (any, error) {
				return nil, lo.WaitFor(copts) //nolint:wrapcheck
			}), nil
		}),
	}
	return withPageNetworkCalls(vu, lo.Page(), maps)
}

func parseLocatorOptions(rt *sobek.Runtime, opts sobek.Value) *common.LocatorOptions {
	if k6common.IsNullish(opts) {
		return nil
	}

	var popts common.LocatorOptions

	obj := opts.ToObject(rt)
	for _, k := range obj.Keys() {
		switch k {
		case "hasText":
			popts.HasText = escapeForTextSelector(obj.Get(k))
		case "hasNotText":
			popts.HasNotText = escapeForTextSelector(obj.Get(k))
		}
	}

	return &popts
}

// escapeForTextSelector formats a hasText or hasNotText value as a selector
// body the way Playwright does. A string becomes a quoted, case-insensitive
// substring match, and an empty string means no filter.
func escapeForTextSelector(v sobek.Value) string {
	if re, ok := v.(*sobek.Object); ok && re.ClassName() == "RegExp" {
		return escapeRegexForSelector(re)
	}
	s := v.String()
	if s == "" {
		return ""
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) //nolint:errchkjson // encoding a string cannot fail
	return strings.TrimSuffix(b.String(), "\n") + "i"
}

// escapeRegexForSelector escapes the quotes and >> in a RegExp, so that the
// selector parser in common/selectors.go doesn't read them as quotes or part
// separators. It reads escapes the same way that parser does.
func escapeRegexForSelector(re *sobek.Object) string {
	s := re.String()
	// Unicode-mode regexes reject identity escapes such as \", so keep them as is.
	if strings.ContainsAny(re.Get("flags").String(), "uv") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s):
			b.WriteByte(c)
			i++
			b.WriteByte(s[i])
		case c == '"' || c == '\'' || c == '`':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c == '>' && i+1 < len(s) && s[i+1] == '>':
			b.WriteString(`\>\>`)
			i++
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// parseFrameIsInViewportOptions parses the frame isInViewport options from a Sobek value.
func parseFrameIsInViewportOptions(
	rt *sobek.Runtime, opts sobek.Value, defaultTimeout time.Duration,
) (*common.FrameIsInViewportOptions, error) {
	vopts := common.NewFrameIsInViewportOptions(defaultTimeout)
	if k6common.IsNullish(opts) {
		return vopts, nil
	}

	err := parseFrameBaseOptions(&vopts.FrameBaseOptions, rt, opts)
	if err != nil {
		return vopts, err
	}
	obj := opts.ToObject(rt)
	for _, k := range obj.Keys() {
		if k == "ratio" {
			vopts.Ratio = obj.Get(k).ToFloat()
		}
	}

	return vopts, nil
}
