// SPDX-License-Identifier: Apache-2.0
package cf_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/cloudfoundry/go-cfclient/v3/config"
	"github.com/muto-io/muto/core/agent"
	"github.com/muto-io/muto/platform/cf"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

// newFakeCFAPIServer returns a test server that serves just enough of the CF
// API.
func newFakeCFAPIServer(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"links": map[string]any{
				"login": map[string]any{"href": srv.URL},
				"uaa":   map[string]any{"href": srv.URL},
			},
		})
	})
	mux.HandleFunc("/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "fake-access-token",
			"token_type":    "bearer",
			"refresh_token": "fake-refresh-token",
			"expires_in":    3600,
		})
	})
	return srv
}

func TestNewRealCFClientConstructsSuccessfully(t *testing.T) {
	srv := newFakeCFAPIServer(t)

	_, err := cf.NewRealCFClient(srv.URL, "user", "pass")
	if err != nil {
		t.Fatalf("NewRealCFClient: %v", err)
	}
}

func TestConfigHttpClientOptionCarriesOtelhttpTransport(t *testing.T) {
	srv := newFakeCFAPIServer(t)

	wrapped := &http.Client{Transport: otelhttp.NewTransport(http.DefaultTransport)}
	cfg, err := config.New(srv.URL, config.UserPassword("user", "pass"),
		config.HttpClient(wrapped))
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	want := reflect.TypeOf(wrapped.Transport)
	if got := reflect.TypeOf(cfg.HTTPClient().Transport); got != want {
		t.Errorf("cfg.HTTPClient().Transport = %v, want %v", got, want)
	}
}

func TestNewRealCFClientRecordsOtelSpan(t *testing.T) {
	srv := newFakeCFAPIServer(t)

	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	prevProvider := otel.GetTracerProvider()
	otel.SetTracerProvider(tp)
	defer otel.SetTracerProvider(prevProvider)

	_, err := cf.NewRealCFClient(srv.URL, "user", "pass")
	if err != nil {
		t.Fatalf("NewRealCFClient: %v", err)
	}

	var foundClientSpan bool
	for _, s := range sr.Ended() {
		if s.SpanKind() == trace.SpanKindClient {
			foundClientSpan = true
			break
		}
	}
	if !foundClientSpan {
		t.Error("expected at least one client-kind span recorded via the otelhttp-wrapped transport during construction, got none - this would fail if client.go's Transport wrap were reverted")
	}
}

func TestFindTaskByName(t *testing.T) {
	newClient := func(t *testing.T, tasks func(srvURL string, w http.ResponseWriter, r *http.Request)) cf.CFClient {
		t.Helper()
		srv := newFakeCFAPIServer(t)
		srv.Config.Handler.(*http.ServeMux).HandleFunc("/v3/tasks", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			tasks(srv.URL, w, r)
		})
		client, err := cf.NewRealCFClient(srv.URL, "user", "pass")
		if err != nil {
			t.Fatalf("NewRealCFClient: %v", err)
		}
		return client
	}
	reply := func(w http.ResponseWriter, next string, guids ...string) {
		resources := []map[string]any{}
		for _, guid := range guids {
			resources = append(resources, map[string]any{"guid": guid, "name": "job-worker-uid"})
		}
		pagination := map[string]any{}
		if next != "" {
			pagination["next"] = map[string]any{"href": next}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"pagination": pagination, "resources": resources})
	}

	t.Run("oldest match across pages", func(t *testing.T) {
		var queries []url.Values
		client := newClient(t, func(srvURL string, w http.ResponseWriter, r *http.Request) {
			queries = append(queries, r.URL.Query())
			if r.URL.Query().Get("page") == "2" {
				reply(w, "", "task-new")
				return
			}
			reply(w, srvURL+"/v3/tasks?page=2&per_page=50", "task-old")
		})

		task, err := client.FindTaskByName(context.Background(), "space-1", "job-worker-uid")
		if err != nil {
			t.Fatal(err)
		}
		if task == nil || task.GUID != "task-old" {
			t.Fatalf("expected task-old, got %+v", task)
		}
		first := queries[0]
		if first.Get("names") != "job-worker-uid" || first.Get("space_guids") != "space-1" || first.Get("order_by") != "created_at" || first.Has("states") {
			t.Errorf("unexpected query %v", first)
		}
	})

	t.Run("skips tasks CF never started", func(t *testing.T) {
		failed := func(guid, reason string) map[string]any {
			return map[string]any{"guid": guid, "name": "job-worker-uid", "state": "FAILED", "result": map[string]any{"failure_reason": reason}}
		}
		unstarted := failed("task-unstarted", "Unable to request task to be run")
		expired := failed("task-expired", "Task expired in PENDING state")
		later := map[string]any{"guid": "task-new", "name": "job-worker-uid", "state": "RUNNING"}
		otherCase := map[string]any{"guid": "task-other", "name": "job-Worker-uid", "state": "RUNNING"}
		cases := map[string]struct {
			resources []map[string]any
			want      string
		}{
			"nothing else":        {[]map[string]any{unstarted}, ""},
			"later task":          {[]map[string]any{unstarted, later}, "task-new"},
			"expired in PENDING":  {[]map[string]any{expired}, ""},
			"other case only":     {[]map[string]any{otherCase}, ""},
			"other case is older": {[]map[string]any{otherCase, later}, "task-new"},
			"ran and then failed": {[]map[string]any{failed("task-ran", "Exited with status 1")}, "task-ran"},
		}
		for label, tc := range cases {
			t.Run(label, func(t *testing.T) {
				client := newClient(t, func(_ string, w http.ResponseWriter, _ *http.Request) {
					_ = json.NewEncoder(w).Encode(map[string]any{"pagination": map[string]any{}, "resources": tc.resources})
				})
				task, err := client.FindTaskByName(context.Background(), "space-1", "job-worker-uid")
				if err != nil {
					t.Fatal(err)
				}
				got := ""
				if task != nil {
					got = task.GUID
				}
				if got != tc.want {
					t.Errorf("task = %q, want %q", got, tc.want)
				}
			})
		}
	})

	t.Run("no match", func(t *testing.T) {
		client := newClient(t, func(_ string, w http.ResponseWriter, _ *http.Request) { reply(w, "") })
		task, err := client.FindTaskByName(context.Background(), "space-1", "job-worker-uid")
		if err != nil || task != nil {
			t.Fatalf("expected nil, nil; got %+v, %v", task, err)
		}
	})

	t.Run("API error", func(t *testing.T) {
		client := newClient(t, func(_ string, w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		})
		task, err := client.FindTaskByName(context.Background(), "space-1", "job-worker-uid")
		if err == nil || task != nil {
			t.Fatalf("expected an error and no task; got %+v, %v", task, err)
		}
	})
}

func TestNameFiltersEscapeCommasAndPercent(t *testing.T) {
	srv := newFakeCFAPIServer(t)
	names := map[string]string{}
	for _, path := range []string{"/v3/apps", "/v3/organizations", "/v3/spaces"} {
		srv.Config.Handler.(*http.ServeMux).HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			// Cloud Controller URL-decodes this once more, after splitting at commas.
			names[path] = r.URL.Query().Get("names")
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"pagination": map[string]any{}, "resources": []any{}})
		})
	}
	client, err := cf.NewRealCFClient(srv.URL, "user", "pass")
	if err != nil {
		t.Fatalf("NewRealCFClient: %v", err)
	}

	// All three find nothing; only the query they sent matters.
	_, _ = client.GetAppByName(context.Background(), "a,b%41", "space-1")
	_, _ = client.GetOrgByName(context.Background(), "a,b%41")
	_, _ = client.GetSpaceByName(context.Background(), "org-1", "a,b%41")

	want := map[string]string{"/v3/apps": "a%2Cb%2541", "/v3/organizations": "a%2Cb%2541", "/v3/spaces": "a%2Cb%2541"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("names filters = %v, want %v", names, want)
	}
}

func TestPushAppDockerImage(t *testing.T) {
	type build struct {
		state string
		age   time.Duration
	}
	type fake struct {
		appExists, hasDroplet bool
		latest                *build // the app's newest build
	}
	run := func(t *testing.T, f fake) (posted map[string]map[string]any, err error) {
		t.Helper()
		posted = map[string]map[string]any{}
		srv := newFakeCFAPIServer(t)
		mux := srv.Config.Handler.(*http.ServeMux)
		reply := func(w http.ResponseWriter, status int, body map[string]any) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(body)
		}
		handle := func(pattern string, h func(w http.ResponseWriter)) {
			mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					body := map[string]any{}
					_ = json.NewDecoder(r.Body).Decode(&body)
					posted[r.Method+" "+r.URL.Path] = body
				}
				h(w)
			})
		}
		page := func(resources ...any) map[string]any {
			return map[string]any{"pagination": map[string]any{}, "resources": append([]any{}, resources...)}
		}
		handle("GET /v3/apps", func(w http.ResponseWriter) {
			if f.appExists {
				reply(w, http.StatusOK, page(map[string]any{"guid": "app-1", "name": "runner"}))
				return
			}
			reply(w, http.StatusOK, page())
		})
		handle("POST /v3/apps", func(w http.ResponseWriter) {
			reply(w, http.StatusCreated, map[string]any{"guid": "app-1", "name": "runner"})
		})
		handle("GET /v3/apps/app-1/relationships/current_droplet", func(w http.ResponseWriter) {
			if f.hasDroplet {
				reply(w, http.StatusOK, map[string]any{"data": map[string]any{"guid": "droplet-1"}})
				return
			}
			reply(w, http.StatusNotFound, map[string]any{"errors": []any{map[string]any{"code": 10010, "title": "CF-ResourceNotFound"}}})
		})
		handle("GET /v3/apps/app-1/builds", func(w http.ResponseWriter) {
			if f.latest == nil {
				reply(w, http.StatusOK, page())
				return
			}
			reply(w, http.StatusOK, page(map[string]any{
				"guid": "build-1", "state": f.latest.state, "error": "no such image",
				"updated_at": time.Now().Add(-f.latest.age).Format(time.RFC3339),
				"droplet":    map[string]any{"guid": "droplet-1"},
			}))
		})
		handle("POST /v3/packages", func(w http.ResponseWriter) {
			reply(w, http.StatusCreated, map[string]any{"guid": "package-1", "type": "docker", "data": map[string]any{"image": "busybox:1"}})
		})
		handle("POST /v3/builds", func(w http.ResponseWriter) {
			reply(w, http.StatusCreated, map[string]any{"guid": "build-2", "state": "STAGING"})
		})
		handle("PATCH /v3/apps/app-1/relationships/current_droplet", func(w http.ResponseWriter) {
			reply(w, http.StatusOK, map[string]any{"data": map[string]any{"guid": "droplet-1"}})
		})

		client, err := cf.NewRealCFClient(srv.URL, "user", "pass")
		if err != nil {
			t.Fatalf("NewRealCFClient: %v", err)
		}
		app, err := client.PushApp(context.Background(), cf.PushRequest{Name: "runner", SpaceGUID: "space-1", DockerImage: "busybox:1"})
		if err == nil && app.GUID != "app-1" {
			t.Errorf("app GUID = %q", app.GUID)
		}
		return posted, err
	}
	const setDroplet = "PATCH /v3/apps/app-1/relationships/current_droplet"

	t.Run("creates a new app and starts staging", func(t *testing.T) {
		posted, err := run(t, fake{})
		if !errors.Is(err, agent.ErrNotReady) {
			t.Fatalf("expected ErrNotReady, got %v", err)
		}
		for _, call := range []string{"POST /v3/apps", "POST /v3/packages", "POST /v3/builds"} {
			if posted[call] == nil {
				t.Errorf("missing %s", call)
			}
		}
		// CF rejects an image in the app's lifecycle; it belongs to the package.
		want := map[string]any{"type": "docker", "data": map[string]any{}}
		if got := posted["POST /v3/apps"]["lifecycle"]; !reflect.DeepEqual(got, want) {
			t.Errorf("lifecycle = %v", got)
		}
	})

	t.Run("leaves a staged app alone", func(t *testing.T) {
		posted, err := run(t, fake{appExists: true, hasDroplet: true})
		if err != nil || len(posted) != 0 {
			t.Errorf("expected no writes and no error, got %v, %v", posted, err)
		}
	})

	t.Run("waits for a running build", func(t *testing.T) {
		posted, err := run(t, fake{appExists: true, latest: &build{state: "STAGING"}})
		if !errors.Is(err, agent.ErrNotReady) || len(posted) != 0 {
			t.Errorf("expected ErrNotReady and no writes, got %v, %v", err, posted)
		}
	})

	t.Run("uses a finished build", func(t *testing.T) {
		posted, err := run(t, fake{appExists: true, latest: &build{state: "STAGED"}})
		if err != nil || len(posted) != 1 || posted[setDroplet] == nil {
			t.Errorf("expected only the droplet to be set, got %v, %v", posted, err)
		}
	})

	t.Run("reports a fresh failure", func(t *testing.T) {
		posted, err := run(t, fake{appExists: true, latest: &build{state: "FAILED"}})
		if err == nil || errors.Is(err, agent.ErrNotReady) || !strings.Contains(err.Error(), "no such image") {
			t.Fatalf("expected the build error, got %v", err)
		}
		if len(posted) != 0 {
			t.Errorf("expected no writes, got %v", posted)
		}
	})

	t.Run("stages again after an old failure", func(t *testing.T) {
		posted, err := run(t, fake{appExists: true, latest: &build{state: "FAILED", age: time.Hour}})
		if !errors.Is(err, agent.ErrNotReady) || posted["POST /v3/builds"] == nil {
			t.Errorf("expected a new build, got %v, %v", err, posted)
		}
	})
}
