package browser

import (
	"github.com/grafana/sobek"

	"go.k6.io/k6/v2/internal/js/modules/k6/browser/common"
)

func mapRequestEvent(vu moduleVU, event common.PageEvent) mapping {
	r := event.Request

	return mapRequest(vu, r)
}

// mapRequest to the JS module.
func mapRequest(vu moduleVU, r *common.Request) mapping {
	rt := vu.Runtime()
	maps := mapping{
		"allHeaders": passiveCall(func() *sobek.Promise {
			return promise(vu, func() (any, error) {
				r.WaitForRawHeaders()
				return r.AllHeaders(), nil
			})
		}),
		"frame": passiveCall(func() *sobek.Object {
			mf := mapFrame(vu, r.Frame())
			return rt.ToValue(mf).ToObject(rt)
		}),
		"headerValue": passiveCall(func(name string) *sobek.Promise {
			return promise(vu, func() (any, error) {
				r.WaitForRawHeaders()
				v, ok := r.HeaderValue(name)
				if !ok {
					return nil, nil
				}

				return v, nil
			})
		}),
		"headers": passiveCall(r.Headers),
		"headersArray": passiveCall(func() *sobek.Promise {
			return promise(vu, func() (any, error) {
				r.WaitForRawHeaders()
				return r.HeadersArray(), nil
			})
		}),
		"isNavigationRequest": passiveCall(r.IsNavigationRequest),
		"method":              passiveCall(r.Method),
		"postData": passiveCall(func() any {
			p := r.PostData()
			if p == "" {
				return nil
			}
			return p
		}),
		"postDataBuffer": passiveCall(func() any {
			p := r.PostDataBuffer()
			if len(p) == 0 {
				return nil
			}
			return rt.NewArrayBuffer(p)
		}),
		"resourceType": passiveCall(r.ResourceType),
		"response": passiveCall(func() *sobek.Promise {
			return promise(vu, func() (any, error) {
				// Wait off the JS event loop until the response arrives or the
				// request finishes/fails. Returning immediately would yield null
				// when called from page.on('request'), before CDP has delivered
				// the response.
				r.WaitForResponse()
				resp := r.Response()
				if resp == nil {
					return nil, nil
				}
				return mapResponse(vu, resp), nil
			})
		}),
		"size":    passiveCall(r.Size),
		"timing":  passiveCall(r.Timing),
		"url":     passiveCall(r.URL),
		"failure": passiveCall(r.Failure),
	}

	return finishMapping(maps)
}
