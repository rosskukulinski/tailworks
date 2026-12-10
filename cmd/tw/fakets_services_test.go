package main_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// serveService is fakeTS's Services API (GET and PUT
// /tailnet/-/services/<name>), enough for a deploy that creates its
// Service (#750: the mcp template has one). Called with f.mu held.
func (f *fakeTS) serveService(w http.ResponseWriter, r *http.Request) {
	name, _ := url.PathUnescape(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
	if f.services == nil {
		f.services = map[string]map[string]any{}
	}
	switch r.Method {
	case "GET":
		s, ok := f.services[name]
		if !ok {
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"not found"}`))
			return
		}
		json.NewEncoder(w).Encode(s)
	case "PUT":
		var s map[string]any
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			w.WriteHeader(400)
			return
		}
		s["addrs"] = []string{"100.100.100.1"}
		f.services[name] = s
		json.NewEncoder(w).Encode(s)
	default:
		w.WriteHeader(405)
	}
}
