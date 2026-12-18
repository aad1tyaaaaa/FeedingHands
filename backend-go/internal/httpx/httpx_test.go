package httpx

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGzipJSONAndSkipBinary(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /json", func(w http.ResponseWriter, r *http.Request) {
		JSON(w, http.StatusOK, map[string]string{"hello": "world"})
	})
	mux.HandleFunc("GET /img", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("png-bytes"))
	})
	h := Gzip(mux)

	req := httptest.NewRequest(http.MethodGet, "/json", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Content-Encoding"); got != "gzip" {
		t.Fatalf("Content-Encoding = %q, want gzip", got)
	}
	gr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(gr)
	_ = gr.Close()
	if err != nil || string(body) != "{\"hello\":\"world\"}\n" {
		t.Fatalf("decompressed = %q, err = %v", string(body), err)
	}

	reqImg := httptest.NewRequest(http.MethodGet, "/img", nil)
	reqImg.Header.Set("Accept-Encoding", "gzip")
	recImg := httptest.NewRecorder()
	h.ServeHTTP(recImg, reqImg)
	if got := recImg.Header().Get("Content-Encoding"); got != "" {
		t.Fatalf("image Content-Encoding = %q, want empty", got)
	}
	if recImg.Body.String() != "png-bytes" {
		t.Fatalf("image body = %q", recImg.Body.String())
	}
}
