package hostdtest

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// fakeServicesAPI is fakeTailscaleAPI's Services API (GET and PUT
// /tailnet/-/services/<name>), so a deploy that creates its Service works
// (#750: the mcp template has one).
func fakeServicesAPI(mu *sync.Mutex, services map[string]map[string]any, w http.ResponseWriter, r *http.Request) {
	name, _ := url.PathUnescape(r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:])
	mu.Lock()
	defer mu.Unlock()
	switch r.Method {
	case "GET":
		s, ok := services[name]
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
		services[name] = s
		json.NewEncoder(w).Encode(s)
	default:
		w.WriteHeader(405)
	}
}
