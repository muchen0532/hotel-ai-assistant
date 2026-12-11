package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQdrantProviderContract(t *testing.T) {
	var paths []string
	p := providers{
		embeddingURL: "https://embedding.test/v1", embeddingKey: "test", embeddingModel: "fixture",
		qdrantURL: "https://qdrant.test", qdrantKey: "test",
		http: &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
			var data object
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
				t.Fatal(err)
			}
			paths = append(paths, r.URL.Path)
			response := `{"data":[{"embedding":[0.1,0.2]}]}`
			switch r.URL.Path {
			case "/v1/embeddings":
				if data["input"] != "晚餐" || r.Header.Get("Authorization") != "Bearer test" {
					t.Fatalf("embedding request: %v", data)
				}
			case "/collections/nexstay_knowledge/points/query":
				encoded, _ := json.Marshal(data)
				for _, part := range []string{`"key":"hotel_id"`, `"value":"nexstay"`, `"key":"doc_type"`, `"value":"restaurant"`, `"query":[0.1,0.2]`} {
					if !strings.Contains(string(encoded), part) {
						t.Fatalf("missing %s in %s", part, encoded)
					}
				}
				response = `{"result":{"points":[{"payload":{"name":"First"}},{"payload":{"name":"Second"}}]}}`
			default:
				t.Fatalf("unexpected endpoint %s", r.URL)
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
		})},
	}
	names, err := p.Names(context.Background(), "nexstay", "晚餐", "restaurant")
	if err != nil || strings.Join(names, ",") != "First,Second" || len(paths) != 2 {
		t.Fatalf("lookup: %v %v %v", names, paths, err)
	}
}
