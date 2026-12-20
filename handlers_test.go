package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func request(t *testing.T, h http.Handler, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	if w.Code != want {
		t.Fatalf("%s %s: got %d %s, want %d", method, path, w.Code, w.Body.String(), want)
	}
	if want >= 400 {
		var payload map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatalf("invalid error JSON: %v", err)
		}
		message, ok := payload["error"].(string)
		if !ok || strings.TrimSpace(message) == "" || len(payload) != 1 {
			t.Fatalf("invalid error response: %v", payload)
		}
	}
	if want != http.StatusNoContent && w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("unexpected content type: %s", w.Header().Get("Content-Type"))
	}
	return w
}

func decodeAsset(t *testing.T, w *httptest.ResponseRecorder) Asset {
	t.Helper()
	var a Asset
	if err := json.Unmarshal(w.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAssetLifecycle(t *testing.T) {
	h := NewHandler(NewStore())
	w := request(t, h, "GET", "/api/assets", "", 200)
	if strings.TrimSpace(w.Body.String()) != "[]" {
		t.Fatalf("expected empty array, got %s", w.Body.String())
	}
	body := `{"ip":"192.168.1.100","port":443,"service":"  https  "}`
	a := decodeAsset(t, request(t, h, "POST", "/api/assets", body, 201))
	if a.ID != 1 || a.IP != "192.168.1.100" || a.Port != 443 || a.Service != "https" {
		t.Fatalf("unexpected asset: %+v", a)
	}
	created, err := time.Parse(time.RFC3339, a.CreatedAt)
	if err != nil || time.Since(created) < -time.Second || time.Since(created) > 5*time.Second {
		t.Fatalf("invalid creation timestamp: %s", a.CreatedAt)
	}
	path := fmt.Sprintf("/api/assets/%d", a.ID)
	if got := decodeAsset(t, request(t, h, "GET", path, "", 200)); got != a {
		t.Fatalf("detail mismatch: %+v", got)
	}
	var list []Asset
	w = request(t, h, "GET", "/api/assets", "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil || len(list) != 1 || list[0] != a {
		t.Fatalf("list mismatch: %s", w.Body.String())
	}
	request(t, h, "POST", "/api/assets", body, 409)
	w = request(t, h, "DELETE", path, "", 204)
	if w.Body.Len() != 0 {
		t.Fatal("204 must have empty response body")
	}
	request(t, h, "GET", path, "", 404)
	request(t, h, "DELETE", path, "", 404)
	b := decodeAsset(t, request(t, h, "POST", "/api/assets", body, 201))
	if b.ID <= a.ID {
		t.Fatal("deleted IDs must not be reused")
	}
}

func TestCreateValidation(t *testing.T) {
	cases := map[string]string{
		"invalid IP":       `{"ip":"999.1.1.1","port":80,"service":"http"}`,
		"hostname":         `{"ip":"example.com","port":80,"service":"http"}`,
		"zone":             `{"ip":"fe80::1%eth0","port":80,"service":"http"}`,
		"zero port":        `{"ip":"127.0.0.1","port":0,"service":"http"}`,
		"high port":        `{"ip":"127.0.0.1","port":65536,"service":"http"}`,
		"negative port":    `{"ip":"127.0.0.1","port":-1,"service":"http"}`,
		"blank service":    `{"ip":"127.0.0.1","port":80,"service":" \t "}`,
		"missing service":  `{"ip":"127.0.0.1","port":80}`,
		"missing IP":       `{"port":80,"service":"http"}`,
		"missing port":     `{"ip":"127.0.0.1","service":"http"}`,
		"wrong type":       `{"ip":"127.0.0.1","port":"80","service":"http"}`,
		"fraction":         `{"ip":"127.0.0.1","port":80.5,"service":"http"}`,
		"unknown field":    `{"ip":"127.0.0.1","port":80,"service":"http","extra":1}`,
		"malformed":        `{"ip":`,
		"multiple values":  `{"ip":"127.0.0.1","port":80,"service":"http"} {}`,
		"trailing garbage": `{"ip":"127.0.0.1","port":80,"service":"http"} x`,
		"null":             `null`,
		"array":            `[]`,
		"empty":            ``,
		"oversized":        strings.Repeat(" ", 1<<20) + `{}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s := NewStore()
			request(t, NewHandler(s), "POST", "/api/assets", body, 400)
			if len(s.List()) != 0 {
				t.Fatal("invalid request changed store")
			}
		})
	}
}

func TestIDs(t *testing.T) {
	h := NewHandler(NewStore())
	for _, method := range []string{"GET", "DELETE"} {
		for _, id := range []string{"0", "-1", "+1", "1.5", "abc", "9223372036854775808"} {
			t.Run(method+id, func(t *testing.T) {
				request(t, h, method, "/api/assets/"+id, "", 400)
			})
		}
		request(t, h, method, "/api/assets/9223372036854775807", "", 404)
	}
}

func TestAddressNormalizationAndPortBoundaries(t *testing.T) {
	h := NewHandler(NewStore())
	a := decodeAsset(t, request(t, h, "POST", "/api/assets", `{"ip":"2001:0db8:0:0:0:0:0:1","port":1,"service":"tcp"}`, 201))
	if a.IP != "2001:db8::1" {
		t.Fatalf("unexpected normalized IP: %s", a.IP)
	}
	request(t, h, "POST", "/api/assets", `{"ip":"2001:db8::1","port":1,"service":"tcp"}`, 409)
	request(t, h, "POST", "/api/assets", `{"ip":"2001:db8::1","port":65535,"service":"tcp"}`, 201)
	request(t, h, "POST", "/api/assets", `{"ip":"127.0.0.1","port":80,"service":"http"}`, 201)
	request(t, h, "POST", "/api/assets", `{"ip":"::ffff:127.0.0.1","port":80,"service":"http"}`, 409)
}

func TestHealth(t *testing.T) {
	w := request(t, NewHandler(NewStore()), "GET", "/health", "", 200)
	var result map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result["status"] != "ok" || len(result) != 1 {
		t.Fatalf("unexpected health: %s", w.Body.String())
	}
}

// Use real HTTP connections to exercise concurrent requests through the server.
func TestConcurrentCreateAndDelete(t *testing.T) {
	server := httptest.NewServer(NewHandler(NewStore()))
	defer server.Close()
	client := server.Client()
	client.Timeout = 10 * time.Second
	const count = 100
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			body := fmt.Sprintf(`{"ip":"192.0.2.1","port":%d,"service":"tcp"}`, i+1)
			resp, err := client.Post(server.URL+"/api/assets", "application/json", strings.NewReader(body))
			if err != nil {
				t.Error(err)
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != 201 {
				t.Errorf("create returned %d", resp.StatusCode)
			}
		}(i)
	}
	wg.Wait()
	resp, err := client.Get(server.URL + "/api/assets")
	if err != nil {
		t.Fatal(err)
	}
	var assets []Asset
	err = json.NewDecoder(resp.Body).Decode(&assets)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || len(assets) != count {
		t.Fatalf("expected %d assets, got %d: %v", count, len(assets), err)
	}
	for i, a := range assets {
		if a.ID != int64(i+1) {
			t.Fatalf("IDs not unique and sorted: %+v", assets)
		}
	}
	// Mix deletes, creates, detail reads and list snapshots.
	for _, a := range assets {
		wg.Add(1)
		go func(a Asset) {
			defer wg.Done()
			req, _ := http.NewRequest("DELETE", fmt.Sprintf("%s/api/assets/%d", server.URL, a.ID), nil)
			r, err := client.Do(req)
			if err != nil {
				t.Error(err)
				return
			}
			r.Body.Close()
			if r.StatusCode != 204 {
				t.Errorf("delete returned %d", r.StatusCode)
			}
			body := fmt.Sprintf(`{"ip":"192.0.2.1","port":%d,"service":"tcp"}`, a.Port)
			r, err = client.Post(server.URL+"/api/assets", "application/json", strings.NewReader(body))
			if err != nil {
				t.Error(err)
				return
			}
			r.Body.Close()
			if r.StatusCode != 201 {
				t.Errorf("recreate returned %d", r.StatusCode)
			}
			for _, path := range []string{"/api/assets", fmt.Sprintf("/api/assets/%d", a.ID)} {
				r, err = client.Get(server.URL + path)
				if err != nil {
					t.Error(err)
					continue
				}
				io.Copy(io.Discard, r.Body)
				r.Body.Close()
				want := 200
				if path != "/api/assets" {
					want = 404
				}
				if r.StatusCode != want {
					t.Errorf("GET %s: %d", path, r.StatusCode)
				}
			}
		}(a)
	}
	wg.Wait()
	resp, err = client.Get(server.URL + "/api/assets")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&assets); err != nil || len(assets) != count {
		t.Fatalf("unexpected final list: %d assets, %v", len(assets), err)
	}
	for i, a := range assets {
		if a.ID != int64(count+i+1) {
			t.Fatalf("unexpected final ID: %d", a.ID)
		}
	}
}

func TestConcurrentDuplicateCreate(t *testing.T) {
	h := NewHandler(NewStore())
	statuses := make(chan int, 100)
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", "/api/assets", strings.NewReader(`{"ip":"127.0.0.1","port":80,"service":"http"}`)))
			statuses <- w.Code
		}()
	}
	wg.Wait()
	close(statuses)
	successes := 0
	for status := range statuses {
		if status == 201 {
			successes++
		} else if status != 409 {
			t.Errorf("unexpected status %d", status)
		}
	}
	if successes != 1 {
		t.Fatalf("expected exactly one successful creation, got %d", successes)
	}
}
