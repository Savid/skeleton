package server

import (
	"context"
	"mime"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/go-faster/yaml"

	"github.com/savid/skeleton/api"
)

// A request example supplies concrete path/query parameters and a JSON body
// when the operation needs them. Key by operationId, since methods share paths.
type requestExample struct {
	target string
	body   string
}

func TestEveryOperationIsServed(t *testing.T) {
	t.Parallel()

	checkOperations(t, api.Spec, newTestServer(t).Handler(), map[string]requestExample{})
}

func checkOperations(t *testing.T, document []byte, handler http.Handler, examples map[string]requestExample) {
	t.Helper()

	var spec struct {
		Paths map[string]map[string]any `yaml:"paths"`
	}
	if err := yaml.Unmarshal(document, &spec); err != nil {
		t.Fatal(err)
	}

	operations := 0

	for path, item := range spec.Paths {
		for method, raw := range item {
			switch method {
			case "get", "post", "put", "patch", "delete", "head", "options", "trace":
			default:
				continue
			}

			op, _ := raw.(map[string]any)
			id, _ := op["operationId"].(string)
			responses, _ := op["responses"].(map[string]any)

			operations++
			t.Run(id, func(t *testing.T) {
				t.Parallel()

				example := examples[id]
				target := example.target
				if target == "" {
					target = path
				}

				if strings.Contains(target, "{") {
					t.Fatalf("provide a concrete request target for %s", path)
				}

				rec := serveExample(t, handler, strings.ToUpper(method), target, example.body, responses)
				checkSuccess(t, rec, responses)
			})
		}
	}

	if operations == 0 {
		t.Fatal("spec has no operations")
	}
}

func responseContent(raw any) map[string]any {
	response, _ := raw.(map[string]any)
	content, _ := response["content"].(map[string]any)

	return content
}

func serveExample(t *testing.T, h http.Handler, method, target, body string, responses map[string]any) *httptest.ResponseRecorder {
	t.Helper()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	for _, response := range responses {
		if _, stream := responseContent(response)["text/event-stream"]; stream {
			// A cancelled context ends the stream after ogen writes its headers,
			// since the first send sees ctx.Err().
			cancel()
		}
	}

	req := httptest.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	return rec
}

func checkSuccess(t *testing.T, rec *httptest.ResponseRecorder, responses map[string]any) {
	t.Helper()

	response, ok := responses[strconv.Itoa(rec.Code)]
	if !ok {
		response, ok = responses["2XX"]
	}

	if rec.Code/100 != 2 || !ok {
		t.Fatalf("expected a declared success response, got %d %s (an operation with parameters or a body needs a request example)", rec.Code, rec.Body.String())
	}

	content := responseContent(response)
	if len(content) == 0 {
		if rec.Body.Len() != 0 {
			t.Errorf("unexpected body for %d", rec.Code)
		}

		return
	}

	got, _, _ := mime.ParseMediaType(rec.Header().Get("Content-Type"))
	if _, declared := content[got]; !declared {
		t.Errorf("undeclared content type %q for %d", got, rec.Code)
	}
}

func TestContractRequestExamples(t *testing.T) {
	t.Parallel()

	const spec = `
paths:
  /items/{id}:
    parameters: []
    post:
      operationId: addItem
      responses:
        '201':
          content:
            application/json: {}
    delete:
      operationId: deleteItem
      responses:
        '204':
          description: Deleted
`
	mux := http.NewServeMux()
	mux.HandleFunc("POST /items/42", func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength == 0 || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "missing JSON", http.StatusBadRequest)

			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("{}"))
	})
	mux.HandleFunc("DELETE /items/42", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	checkOperations(t, []byte(spec), mux, map[string]requestExample{
		"addItem":    {target: "/items/42", body: "{}"},
		"deleteItem": {target: "/items/42"},
	})
}
