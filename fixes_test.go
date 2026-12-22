package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
)

// Handler-level tests against a fake PostgREST.
//
// The bugs these pin were all in what a handler *sent* to the database -- a
// missing guard on an update, a filter never added, a request made when it
// should not have been -- so the fake records every request and the tests
// assert on those, rather than on a database that is not here.

type recordedRequest struct {
	Method string
	Table  string
	Query  string
	Body   string
}

type fakePostgREST struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	seen   []recordedRequest
	// "METHOD table" -> status and body. Anything unlisted gets a benign
	// default: an empty array, or 1 for an RPC.
	routes map[string]func(r recordedRequest) (int, string)
}

func newFakePostgREST(t *testing.T) *fakePostgREST {
	t.Helper()
	fake := &fakePostgREST{t: t, routes: map[string]func(recordedRequest) (int, string){}}
	fake.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		req := recordedRequest{
			Method: r.Method,
			Table:  strings.TrimPrefix(r.URL.Path, "/rest/v1/"),
			Query:  r.URL.RawQuery,
			Body:   string(body),
		}
		fake.mu.Lock()
		fake.seen = append(fake.seen, req)
		handler := fake.routes[req.Method+" "+req.Table]
		fake.mu.Unlock()

		status, payload := http.StatusOK, "[]"
		if strings.HasPrefix(req.Table, "rpc/") {
			payload = "1"
		}
		if handler != nil {
			status, payload = handler(req)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(payload))
	}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakePostgREST) on(method, table, body string) {
	f.onFunc(method, table, func(recordedRequest) (int, string) { return http.StatusOK, body })
}

func (f *fakePostgREST) onFunc(method, table string, handler func(recordedRequest) (int, string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routes[method+" "+table] = handler
}

func (f *fakePostgREST) requests(method, table string) []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []recordedRequest
	for _, req := range f.seen {
		if req.Method == method && req.Table == table {
			out = append(out, req)
		}
	}
	return out
}

func testConfig() *Config {
	return &Config{
		EmailPepper:         "test-pepper",
		SiteBaseURL:         "https://www.jupiterp.com",
		AllowedEmailDomains: []string{"umd.edu", "terpmail.umd.edu"},
		TriageMaxAttempts:   3,
		AutoApprove:         true,
		AutoApproveMinConf:  0.9,
		// Dispatch runs inline during verification; with triage disabled it
		// only escalates, which the fake absorbs.
		TriageDisabled: true,
	}
}

func servers(t *testing.T) (*fakePostgREST, *ReviewServer, *ModerationServer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	fake := newFakePostgREST(t)
	cfg := testConfig()
	write := NewWriteClient(fake.server.URL, "service-key")
	email := NewEmailSender(cfg, write)
	triage := NewTriageClient(cfg, write)
	return fake, NewReviewServer(cfg, write, email, triage), NewModerationServer(cfg, write, email, triage)
}

func serve(handler gin.HandlerFunc, method, route, target, body string, actor string) *httptest.ResponseRecorder {
	r := gin.New()
	r.Handle(method, route, func(ctx *gin.Context) {
		if actor != "" {
			ctx.Set("actor", actor)
			ctx.Set("moderator", actor)
		}
		ctx.Next()
	}, handler)
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res := httptest.NewRecorder()
	r.ServeHTTP(res, req)
	return res
}

func decodeBody(t *testing.T, res *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(res.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %q", res.Body.String())
	}
	return out
}

const testReviewID = "0b0f4f8e-3a52-4a5e-9d3a-0c1f5b8f2a11"

/* ======================== submit: token insert fails ==================== */

// A verification token that failed to store used to be logged and the email
// sent anyway: a link that could only ever say "not valid", while the review
// held the reviewer's dedupe slot for two days.
func TestSubmitUndoesTheReviewWhenItsTokenCannotBeStored(t *testing.T) {
	fake, reviews, _ := servers(t)
	fake.on(http.MethodGet, "instructors", `[{"id":7,"slug":"shane-walsh","name":"Shane Walsh"}]`)
	fake.on(http.MethodPost, "reviews", `[{"id":"`+testReviewID+`","instructor_id":7,"status":"unverified"}]`)
	fake.onFunc(http.MethodPost, "review_tokens", func(recordedRequest) (int, string) {
		return http.StatusInternalServerError, `{"message":"boom"}`
	})

	res := serve(reviews.HandleSubmit, http.MethodPost, "/v1/reviews", "/v1/reviews",
		`{"instructor_slug":"shane-walsh","rating":4,"email":"student@umd.edu"}`, "")

	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503: %s", res.Code, res.Body.String())
	}
	deletes := fake.requests(http.MethodDelete, "reviews")
	if len(deletes) != 1 || !strings.Contains(deletes[0].Query, "id=eq."+testReviewID) {
		t.Fatalf("the orphaned review was not deleted: %+v", deletes)
	}
	if queued := fake.requests(http.MethodPost, "email_outbox"); len(queued) != 0 {
		t.Fatalf("a verification email was queued for a token that does not exist: %+v", queued)
	}
}

/* ============================ verify: the race ========================== */

func verifyFake(fake *fakePostgREST) {
	fake.on(http.MethodGet, "review_tokens",
		`[{"token_hash":"h","review_id":"`+testReviewID+`","purpose":"verify","expires_at":"2999-01-01T00:00:00Z"}]`)
	fake.on(http.MethodGet, "reviews",
		`[{"id":"`+testReviewID+`","instructor_id":7,"rating":4,"status":"unverified"}]`)
}

// Two visits can both read `unverified`. The one whose guarded update matches
// nothing lost the race, and must hand out nothing -- the winner's key is the
// one that works and the one being emailed.
func TestVerifyThatLosesTheRaceHandsOutNoKey(t *testing.T) {
	fake, reviews, _ := servers(t)
	verifyFake(fake)
	fake.on(http.MethodPatch, "reviews", `[]`)

	res := serve(reviews.HandleVerify, http.MethodGet, "/v1/reviews/verify/:token", "/v1/reviews/verify/tok", "", "")

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", res.Code)
	}
	body := decodeBody(t, res)
	if body["status"] != "already_verified" {
		t.Fatalf("status = %v, want already_verified", body["status"])
	}
	if _, handedOut := body["manage_key"]; handedOut {
		t.Fatal("the losing visit handed out a manage key that does not work")
	}

	patches := fake.requests(http.MethodPatch, "reviews")
	if len(patches) != 1 || !strings.Contains(patches[0].Query, "status=eq.unverified") {
		t.Fatalf("the verify update is not guarded on status: %+v", patches)
	}
}

func TestVerifyThatWinsReturnsTheKey(t *testing.T) {
	fake, reviews, _ := servers(t)
	verifyFake(fake)
	fake.on(http.MethodPatch, "reviews", `[{"id":"`+testReviewID+`"}]`)

	res := serve(reviews.HandleVerify, http.MethodGet, "/v1/reviews/verify/:token", "/v1/reviews/verify/tok", "", "")

	body := decodeBody(t, res)
	if body["status"] != "verified" || body["manage_key"] == "" || body["manage_key"] == nil {
		t.Fatalf("winning verification did not return a key: %v", body)
	}
}

/* =========================== reviewer sessions ========================== */

const sessionSubmitBody = `{"instructor_slug":"shane-walsh","rating":4,"email":"student@umd.edu","session_token":"SESSION"}`

func sessionFake(fake *fakePostgREST, active bool) {
	fake.on(http.MethodGet, "instructors", `[{"id":7,"slug":"shane-walsh","name":"Shane Walsh"}]`)
	fake.on(http.MethodPost, "reviews", `[{"id":"`+testReviewID+`","instructor_id":7,"status":"pending"}]`)
	if active {
		fake.on(http.MethodPost, "rpc/consume_reviewer_session", `true`)
	} else {
		fake.on(http.MethodPost, "rpc/consume_reviewer_session", `false`)
	}
}

// An active session skips the email entirely: no verification token, no
// verify mail, and the review lands where a click would have put it.
func TestSessionSubmitSkipsTheConfirmationEmail(t *testing.T) {
	fake, reviews, _ := servers(t)
	sessionFake(fake, true)

	res := serve(reviews.HandleSubmit, http.MethodPost, "/v1/reviews", "/v1/reviews", sessionSubmitBody, "")

	if res.Code != http.StatusCreated {
		t.Fatalf("status = %d, want 201: %s", res.Code, res.Body.String())
	}
	body := decodeBody(t, res)
	if body["status"] != "submitted" || body["manage_key"] == nil || body["manage_key"] == "" {
		t.Fatalf("session submit did not return a manage key: %v", body)
	}
	if _, minted := body["session_token"]; minted {
		t.Fatal("a session submit minted another session, so one verification could be chained forever")
	}

	consumed := fake.requests(http.MethodPost, "rpc/consume_reviewer_session")
	if len(consumed) != 1 || !strings.Contains(consumed[0].Body, hashEmail("student@umd.edu", "test-pepper")) ||
		strings.Contains(consumed[0].Body, "SESSION") {
		t.Fatalf("the session was not checked against the address hash, or the raw token was sent: %+v", consumed)
	}
	inserts := fake.requests(http.MethodPost, "reviews")
	if len(inserts) != 1 || !strings.Contains(inserts[0].Body, `"status":"pending"`) {
		t.Fatalf("session review was not inserted as pending: %+v", inserts)
	}
	if tokens := fake.requests(http.MethodPost, "review_tokens"); len(tokens) != 0 {
		t.Fatalf("a verification token was minted for a session submit: %+v", tokens)
	}
	if sessions := fake.requests(http.MethodPost, "reviewer_sessions"); len(sessions) != 0 {
		t.Fatalf("a session submit stored a new session: %+v", sessions)
	}
	for _, queued := range fake.requests(http.MethodPost, "email_outbox") {
		if strings.Contains(queued.Body, `"verify"`) {
			t.Fatalf("a verification email was queued for a session submit: %s", queued.Body)
		}
	}
}

// A token the database will not honour falls back to the email flow, with the
// same response a submit without one gets.
func TestInactiveSessionFallsBackToTheEmailFlow(t *testing.T) {
	fake, reviews, _ := servers(t)
	sessionFake(fake, false)
	fake.on(http.MethodPost, "reviews", `[{"id":"`+testReviewID+`","instructor_id":7,"status":"unverified"}]`)

	res := serve(reviews.HandleSubmit, http.MethodPost, "/v1/reviews", "/v1/reviews", sessionSubmitBody, "")

	if res.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202: %s", res.Code, res.Body.String())
	}
	body := decodeBody(t, res)
	if body["status"] != "verification_sent" || body["session_token"] == nil || body["session_token"] == "" {
		t.Fatalf("fallback did not answer like the email flow: %v", body)
	}
	inserts := fake.requests(http.MethodPost, "reviews")
	if len(inserts) != 1 || !strings.Contains(inserts[0].Body, `"status":"unverified"`) {
		t.Fatalf("fallback review was not inserted as unverified: %+v", inserts)
	}
	sessions := fake.requests(http.MethodPost, "reviewer_sessions")
	if len(sessions) != 1 || !strings.Contains(sessions[0].Body, testReviewID) ||
		strings.Contains(sessions[0].Body, body["session_token"].(string)) {
		t.Fatalf("the new session was not stored hashed against its review: %+v", sessions)
	}
}

// The duplicate branch must carry a session token like every other email-flow
// answer, or its absence says "this address already reviewed this professor".
func TestDuplicateSubmitStillReturnsASessionToken(t *testing.T) {
	fake, reviews, _ := servers(t)
	fake.on(http.MethodGet, "instructors", `[{"id":7,"slug":"shane-walsh","name":"Shane Walsh"}]`)
	fake.onFunc(http.MethodPost, "reviews", func(recordedRequest) (int, string) {
		return http.StatusConflict, `{"code":"23505","message":"duplicate key value violates unique constraint \"reviews_one_per_person\""}`
	})

	res := serve(reviews.HandleSubmit, http.MethodPost, "/v1/reviews", "/v1/reviews",
		`{"instructor_slug":"shane-walsh","rating":4,"email":"student@umd.edu"}`, "")

	body := decodeBody(t, res)
	if res.Code != http.StatusAccepted || body["status"] != "verification_sent" || body["session_token"] == nil {
		t.Fatalf("duplicate answered differently from a fresh submit: %d %v", res.Code, body)
	}
	if sessions := fake.requests(http.MethodPost, "reviewer_sessions"); len(sessions) != 0 {
		t.Fatalf("a session was stored for a review that does not exist: %+v", sessions)
	}
}

// Activation used to happen on the link alone, which let someone who submitted
// with another person's address start a session from that person's mail
// scanner opening the link. Verifying must not start one any more.
func TestVerifyAloneStartsNoSession(t *testing.T) {
	fake, reviews, _ := servers(t)
	verifyFake(fake)
	fake.on(http.MethodPatch, "reviews", `[{"id":"`+testReviewID+`"}]`)

	serve(reviews.HandleVerify, http.MethodGet, "/v1/reviews/verify/:token", "/v1/reviews/verify/tok", "", "")

	if patches := fake.requests(http.MethodPatch, "reviewer_sessions"); len(patches) != 0 {
		t.Fatalf("verifying the link touched a session: %+v", patches)
	}
	if calls := fake.requests(http.MethodPost, "rpc/activate_reviewer_session"); len(calls) != 0 {
		t.Fatalf("verifying the link activated a session: %+v", calls)
	}
}

func TestActivationNeedsAConfirmedUnexpiredLinkAndTheSessionToken(t *testing.T) {
	const activateBody = `{"verify_token":"VERIFY","session_tokens":["SESSION-A","SESSION-B"]}`
	cases := []struct {
		name      string
		token     string
		wantRPC   bool
		activated bool
	}{
		{"unknown link", ``, false, false},
		{"link never confirmed", `{"token_hash":"h","review_id":"` + testReviewID + `","expires_at":"2999-01-01T00:00:00Z"}`, false, false},
		{"confirmed link past expiry", `{"token_hash":"h","review_id":"` + testReviewID + `","expires_at":"2000-01-01T00:00:00Z","used_at":"2000-01-01T00:00:00Z"}`, false, false},
		{"confirmed link", `{"token_hash":"h","review_id":"` + testReviewID + `","expires_at":"2999-01-01T00:00:00Z","used_at":"2026-01-01T00:00:00Z"}`, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, reviews, _ := servers(t)
			if tc.token == "" {
				fake.on(http.MethodGet, "review_tokens", `[]`)
			} else {
				fake.on(http.MethodGet, "review_tokens", `[`+tc.token+`]`)
			}
			fake.on(http.MethodPost, "rpc/activate_reviewer_session",
				`[{"token_hash":"`+hashToken("SESSION-B")+`","expires_at":"2026-11-02T20:00:00+00:00"}]`)

			res := serve(reviews.HandleActivateSession, http.MethodPost, "/v1/reviews/sessions", "/v1/reviews/sessions", activateBody, "")

			body := decodeBody(t, res)
			if res.Code != http.StatusOK || body["activated"] != tc.activated {
				t.Fatalf("got %d %v, want activated=%v", res.Code, body, tc.activated)
			}
			calls := fake.requests(http.MethodPost, "rpc/activate_reviewer_session")
			if (len(calls) == 1) != tc.wantRPC {
				t.Fatalf("activation RPC calls = %d, want %v", len(calls), tc.wantRPC)
			}
			if !tc.wantRPC {
				return
			}
			if strings.Contains(calls[0].Body, "SESSION-") ||
				!strings.Contains(calls[0].Body, hashToken("SESSION-A")) ||
				!strings.Contains(calls[0].Body, testReviewID) {
				t.Fatalf("activation did not send the hashed tokens for this review: %s", calls[0].Body)
			}
			if body["token_hash"] != hashToken("SESSION-B") {
				t.Fatalf("response did not say which token is live: %v", body)
			}
		})
	}
}

func TestSessionSubmitThatLandsKeepsItsUse(t *testing.T) {
	fake, reviews, _ := servers(t)
	sessionFake(fake, true)

	serve(reviews.HandleSubmit, http.MethodPost, "/v1/reviews", "/v1/reviews", sessionSubmitBody, "")

	if refunds := fake.requests(http.MethodPost, "rpc/refund_reviewer_session"); len(refunds) != 0 {
		t.Fatalf("a review that landed refunded its session use: %+v", refunds)
	}
}

// A use is spent before the checks so concurrent submits cannot share the last
// one, and given back when the review does not land.
func TestSessionUseIsRefundedWhenTheReviewDoesNotLand(t *testing.T) {
	for _, failure := range []string{"duplicate", "validation", "mail"} {
		t.Run(failure, func(t *testing.T) {
			fake, reviews, _ := servers(t)
			sessionFake(fake, true)
			body := sessionSubmitBody
			switch failure {
			case "duplicate":
				fake.onFunc(http.MethodPost, "reviews", func(recordedRequest) (int, string) {
					return http.StatusConflict, `{"code":"23505","message":"duplicate key value violates unique constraint \"reviews_one_per_person\""}`
				})
			case "validation":
				body = strings.Replace(body, `"rating":4`, `"rating":4.3`, 1)
			case "mail":
				fake.onFunc(http.MethodPost, "email_outbox", func(recordedRequest) (int, string) {
					return http.StatusInternalServerError, `{"message":"boom"}`
				})
			}

			res := serve(reviews.HandleSubmit, http.MethodPost, "/v1/reviews", "/v1/reviews", body, "")

			if res.Code < 400 {
				t.Fatalf("status = %d, want a failure: %s", res.Code, res.Body.String())
			}
			refunds := fake.requests(http.MethodPost, "rpc/refund_reviewer_session")
			if len(refunds) != 1 || !strings.Contains(refunds[0].Body, hashToken("SESSION")) {
				t.Fatalf("the spent use was not refunded: %+v", refunds)
			}
			if failure == "mail" {
				// The queued mail is the only record of the address; a review
				// without it could never be sent a rejection notice.
				deletes := fake.requests(http.MethodDelete, "reviews")
				if len(deletes) != 1 || !strings.Contains(deletes[0].Query, "id=eq."+testReviewID) {
					t.Fatalf("an uncontactable review was kept: %+v", deletes)
				}
				if res.Code != http.StatusServiceUnavailable {
					t.Fatalf("status = %d, want 503", res.Code)
				}
			}
		})
	}
}

/* ================= decide: the classifier and escalated reviews ========= */

func decideFake(fake *fakePostgREST, status string) {
	fake.on(http.MethodGet, "reviews",
		`[{"id":"`+testReviewID+`","instructor_id":7,"rating":4,"status":"`+status+`"}]`)
}

// `escalated` means a person decides. A classifier verdict on one -- late, or
// retried -- used to be applied like any other, so with auto-approve on it
// could publish a review a moderator had deliberately held back.
func TestClassifierCannotDecideAnEscalatedReview(t *testing.T) {
	fake, _, moderation := servers(t)
	decideFake(fake, "escalated")

	res := serve(moderation.HandleDecide, http.MethodPut, "/v1/admin/reviews/:id", "/v1/admin/reviews/"+testReviewID,
		`{"action":"approve","confidence":0.99,"categories":[]}`, "ai")

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 so the workflow does not retry: %s", res.Code, res.Body.String())
	}
	if body := decodeBody(t, res); body["applied"] != false {
		t.Fatalf("applied = %v, want false", body["applied"])
	}
	if patches := fake.requests(http.MethodPatch, "reviews"); len(patches) != 0 {
		t.Fatalf("an escalated review was written by the classifier: %+v", patches)
	}
	recorded := fake.requests(http.MethodPost, "moderation_decisions")
	if len(recorded) != 1 || !strings.Contains(recorded[0].Body, `"applied":false`) {
		t.Fatalf("the shadow comparison was not recorded: %+v", recorded)
	}
}

// And the write itself re-checks, so a human escalating between the
// classifier's read and its write still wins.
func TestClassifierWriteIsGuardedToPending(t *testing.T) {
	fake, _, moderation := servers(t)
	decideFake(fake, "pending")
	fake.on(http.MethodPatch, "reviews", `[{"id":"`+testReviewID+`"}]`)

	serve(moderation.HandleDecide, http.MethodPut, "/v1/admin/reviews/:id", "/v1/admin/reviews/"+testReviewID,
		`{"action":"approve","confidence":0.99,"categories":[]}`, "ai")

	patches := fake.requests(http.MethodPatch, "reviews")
	if len(patches) != 1 || !strings.Contains(patches[0].Query, "status=in.%28pending%29") {
		t.Fatalf("classifier write not guarded to pending: %+v", patches)
	}
}

func TestHumanWriteMayStillDecideEscalated(t *testing.T) {
	fake, _, moderation := servers(t)
	decideFake(fake, "escalated")
	fake.on(http.MethodPatch, "reviews", `[{"id":"`+testReviewID+`"}]`)

	serve(moderation.HandleDecide, http.MethodPut, "/v1/admin/reviews/:id", "/v1/admin/reviews/"+testReviewID,
		`{"action":"approve"}`, "human")

	patches := fake.requests(http.MethodPatch, "reviews")
	if len(patches) != 1 || !strings.Contains(patches[0].Query, "status=in.%28pending%2Cescalated%29") {
		t.Fatalf("human write guard changed: %+v", patches)
	}
}

/* ========================= remove: published reviews ==================== */

func TestRemoveTakesDownAnApprovedReviewAndClosesItsReports(t *testing.T) {
	fake, _, moderation := servers(t)
	decideFake(fake, "approved")
	fake.onFunc(http.MethodPatch, "reviews", func(recordedRequest) (int, string) {
		return http.StatusOK, `[{"id":"` + testReviewID + `"}]`
	})
	fake.on(http.MethodPatch, "review_reports", `[{"id":1},{"id":2}]`)

	res := serve(moderation.HandleDecide, http.MethodPut, "/v1/admin/reviews/:id", "/v1/admin/reviews/"+testReviewID,
		`{"action":"remove","reason":"names a student"}`, "human")

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", res.Code, res.Body.String())
	}
	body := decodeBody(t, res)
	if body["status"] != "rejected" || body["reports_resolved"] != float64(2) {
		t.Fatalf("unexpected response: %v", body)
	}

	patches := fake.requests(http.MethodPatch, "reviews")
	if len(patches) != 1 || !strings.Contains(patches[0].Query, "status=in.%28approved%29") ||
		!strings.Contains(patches[0].Body, `"status":"rejected"`) {
		t.Fatalf("removal write wrong: %+v", patches)
	}
	reports := fake.requests(http.MethodPatch, "review_reports")
	if len(reports) != 1 || !strings.Contains(reports[0].Query, "resolved_at=is.null") ||
		!strings.Contains(reports[0].Body, `"resolution":"removed"`) {
		t.Fatalf("reports not resolved: %+v", reports)
	}
	recorded := fake.requests(http.MethodPost, "moderation_decisions")
	if len(recorded) != 1 || !strings.Contains(recorded[0].Body, `"decision":"remove"`) {
		t.Fatalf("removal not audited as a removal: %+v", recorded)
	}
	if rpc := fake.requests(http.MethodPost, "rpc/refresh_instructor_ratings"); len(rpc) != 1 {
		t.Fatal("rating not recomputed after removal")
	}
}

func TestRemoveIsRefusedWhereItDoesNotApply(t *testing.T) {
	cases := []struct {
		name, status, actor, body string
		want                      int
	}{
		{"classifier", "approved", "ai", `{"action":"remove","reason":"x"}`, http.StatusForbidden},
		{"no reason", "approved", "human", `{"action":"remove"}`, http.StatusBadRequest},
		{"not published", "pending", "human", `{"action":"remove","reason":"x"}`, http.StatusConflict},
		{"already removed", "rejected", "human", `{"action":"remove","reason":"x"}`, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake, _, moderation := servers(t)
			decideFake(fake, tc.status)

			res := serve(moderation.HandleDecide, http.MethodPut, "/v1/admin/reviews/:id",
				"/v1/admin/reviews/"+testReviewID, tc.body, tc.actor)

			if res.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", res.Code, tc.want, res.Body.String())
			}
			if patches := fake.requests(http.MethodPatch, "reviews"); len(patches) != 0 {
				t.Fatalf("review written: %+v", patches)
			}
		})
	}
}

func TestReportsCarryTheReviewTheyAreAbout(t *testing.T) {
	fake, _, moderation := servers(t)
	fake.on(http.MethodGet, "review_reports", `[{"id":3,"review_id":"`+testReviewID+`","reason":"defamatory",
		"detail":null,"created_at":"2026-09-01T00:00:00Z",
		"reviews":{"instructor_id":7,"course_code":"CMSC132","term":202508,"rating":1,
		"title":"t","body":"the text","status":"approved","submitted_at":"2026-08-01T00:00:00Z"}}]`)
	fake.on(http.MethodGet, "instructors", `[{"id":7,"slug":"shane-walsh","name":"Shane Walsh"}]`)

	res := serve(moderation.HandleReports, http.MethodGet, "/v1/admin/reports", "/v1/admin/reports", "", "human")

	var payload struct {
		Reports []struct {
			Instructor string `json:"instructor"`
			Review     struct {
				Body string `json:"body"`
			} `json:"review"`
		} `json:"reports"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil || len(payload.Reports) != 1 {
		t.Fatalf("bad payload %q: %v", res.Body.String(), err)
	}
	if payload.Reports[0].Instructor != "Shane Walsh" || payload.Reports[0].Review.Body != "the text" {
		t.Fatalf("report missing its review: %+v", payload.Reports[0])
	}
	if selects := fake.requests(http.MethodGet, "review_reports"); !strings.Contains(selects[0].Query, "reviews%28") {
		t.Fatalf("reports query does not embed the review: %s", selects[0].Query)
	}
}

func TestDismissingAReportClosesOnlyThatReport(t *testing.T) {
	fake, _, moderation := servers(t)
	fake.on(http.MethodPatch, "review_reports", `[{"id":3}]`)

	res := serve(moderation.HandleResolveReport, http.MethodPost, "/v1/admin/reports/:id", "/v1/admin/reports/3", "", "alice")

	if res.Code != http.StatusOK || decodeBody(t, res)["changed"] != true {
		t.Fatalf("status = %d: %s", res.Code, res.Body.String())
	}
	patches := fake.requests(http.MethodPatch, "review_reports")
	if len(patches) != 1 || !strings.Contains(patches[0].Query, "id=eq.3") ||
		!strings.Contains(patches[0].Body, `"resolution":"dismissed"`) ||
		!strings.Contains(patches[0].Body, `"resolved_by":"alice"`) {
		t.Fatalf("dismissal wrote the wrong thing: %+v", patches)
	}

	bad := serve(moderation.HandleResolveReport, http.MethodPost, "/v1/admin/reports/:id", "/v1/admin/reports/abc", "", "alice")
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("malformed id answered %d", bad.Code)
	}
}

/* ====================== sweep: grade matview refresh ==================== */

func TestSweepRefreshesStaleGradeMatviews(t *testing.T) {
	fake, _, moderation := servers(t)
	fake.on(http.MethodPost, "rpc/refresh_grade_matviews_if_stale", `true`)

	res := serve(moderation.HandleSweep, http.MethodPost, "/v1/admin/sweep", "/v1/admin/sweep", "", "human")

	if res.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", res.Code, res.Body.String())
	}
	if body := decodeBody(t, res); body["grades_refreshed"] != true {
		t.Fatalf("grades_refreshed = %v", body["grades_refreshed"])
	}
	if calls := fake.requests(http.MethodPost, "rpc/refresh_grade_matviews_if_stale"); len(calls) != 1 {
		t.Fatalf("refresh called %d times", len(calls))
	}
}

func TestSweepReportsAFailedGradeRefresh(t *testing.T) {
	fake, _, moderation := servers(t)
	fake.onFunc(http.MethodPost, "rpc/refresh_grade_matviews_if_stale", func(recordedRequest) (int, string) {
		return http.StatusInternalServerError, `{"message":"canceling statement due to statement timeout"}`
	})

	res := serve(moderation.HandleSweep, http.MethodPost, "/v1/admin/sweep", "/v1/admin/sweep", "", "human")

	if res.Code != http.StatusMultiStatus {
		t.Fatalf("status = %d, want 207", res.Code)
	}
	if failures, _ := decodeBody(t, res)["failures"].(map[string]any); failures["grade_matviews"] == nil {
		t.Fatalf("failure not named: %s", res.Body.String())
	}
}

/* ========================== request logging ============================= */

// The verification token is a path segment. Logging the raw path wrote a live
// bearer credential into the log sink on every confirmation.
func TestRequestLogCarriesNoTokenAndAPepperedIP(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(requestLogger("test-pepper"))
	r.GET("/v1/reviews/verify/:token", func(ctx *gin.Context) { ctx.Status(http.StatusOK) })

	req := httptest.NewRequest(http.MethodGet, "/v1/reviews/verify/SECRET-TOKEN-VALUE", nil)
	req.RemoteAddr = "203.0.113.9:1234"
	r.ServeHTTP(httptest.NewRecorder(), req)

	line := buf.String()
	if strings.Contains(line, "SECRET-TOKEN-VALUE") {
		t.Fatalf("token written to the log: %q", line)
	}
	if !strings.Contains(line, "/v1/reviews/verify/:token") {
		t.Fatalf("route template missing: %q", line)
	}
	if !strings.Contains(line, "ip="+hashOpaque("203.0.113.9", "test-pepper")[:12]) {
		t.Fatalf("ip not logged as the peppered hash: %q", line)
	}
}

func TestRequestLogOmitsTheIPWithoutAPepper(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(io.Discard) })

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(requestLogger(""))
	r.GET("/v1/courses", func(ctx *gin.Context) { ctx.Status(http.StatusOK) })
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/v1/courses", nil))

	if strings.Contains(buf.String(), "ip=") {
		t.Fatalf("an unpeppered IP hash is reversible and must not be logged: %q", buf.String())
	}
}

/* ============================ grade reads =============================== */

func gradesRouter(t *testing.T) (*fakePostgREST, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	fake := newFakePostgREST(t)
	client := SupabaseClient{
		Url:         fake.server.URL,
		Key:         "anon",
		cache:       NewLRUCache(defaultCacheCapacity),
		courseCache: NewLRUCache(courseCacheCapacity),
	}
	r := gin.New()
	r.GET("/v1/grades", client.handleGetGrades)
	r.GET("/v1/grades/summary", client.handleGetGradeSummary)
	return fake, r
}

func get(r *gin.Engine, target string) *httptest.ResponseRecorder {
	res := httptest.NewRecorder()
	r.ServeHTTP(res, httptest.NewRequest(http.MethodGet, target, nil))
	return res
}

// A professor's section list should be the sections their summary counts. By
// default it also included the `course` tier -- carried from elsewhere in the
// course, and the least reliable attribution there is.
func TestInstructorGradeSectionsDefaultToTheSummaryTiers(t *testing.T) {
	fake, r := gradesRouter(t)

	get(r, "/v1/grades?instructorSlug=shane-walsh")
	get(r, "/v1/grades?instructorSlug=shane-walsh&instructorSource=reported,lead,testudo,course")
	get(r, "/v1/grades?courseCodes=CMSC132")

	calls := fake.requests(http.MethodGet, "grades")
	if len(calls) != 3 {
		t.Fatalf("expected 3 upstream calls, got %d", len(calls))
	}
	if !strings.Contains(calls[0].Query, "instructor_source=in.%28reported%2Clead%2Ctestudo%29") {
		t.Errorf("instructor filter did not default the tiers: %s", calls[0].Query)
	}
	if !strings.Contains(calls[1].Query, "course%29") {
		t.Errorf("an explicit instructorSource was overridden: %s", calls[1].Query)
	}
	if strings.Contains(calls[2].Query, "instructor_source") {
		t.Errorf("a course-only query gained a tier filter: %s", calls[2].Query)
	}
}

// The two summary groupings still computed per request are refused unnarrowed,
// before anything reaches the database.
func TestUnnarrowedPerRequestSummariesAreRefused(t *testing.T) {
	fake, r := gradesRouter(t)

	for _, target := range []string{
		"/v1/grades/summary?groupBy=instructorTerm",
		"/v1/grades/summary?groupBy=courseInstructorTerm",
		"/v1/grades/summary?groupBy=instructor&includeCarried=true",
	} {
		if res := get(r, target); res.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d, want 400", target, res.Code)
		}
	}
	if calls := fake.requests(http.MethodGet, "instructor_term_grades"); len(calls) != 0 {
		t.Fatal("an unnarrowed request reached the database")
	}

	for _, target := range []string{
		"/v1/grades/summary?groupBy=instructorTerm&instructorSlug=shane-walsh",
		"/v1/grades/summary?groupBy=courseInstructorTerm&courseCodes=CMSC132",
		"/v1/grades/summary?groupBy=courseInstructorTerm&instructorSlug=shane-walsh&term=gte.202408",
		"/v1/grades/summary?groupBy=instructor&includeCarried=true&courseCodes=CMSC132",
		"/v1/grades/summary?groupBy=instructor&includeCarried=true&instructorId=7",
		// Materialized, so unfiltered is fine.
		"/v1/grades/summary?groupBy=course&sortBy=gpa.desc",
		"/v1/grades/summary?groupBy=instructor",
	} {
		if res := get(r, target); res.Code != http.StatusOK {
			t.Errorf("%s answered %d, want 200: %s", target, res.Code, res.Body.String())
		}
	}
}

/* ========================= public review listing ======================== */

func reviewsRouter(t *testing.T) (*fakePostgREST, *gin.Engine) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	fake := newFakePostgREST(t)
	client := SupabaseClient{
		Url:         fake.server.URL,
		Key:         "anon",
		cache:       NewLRUCache(defaultCacheCapacity),
		courseCache: NewLRUCache(courseCacheCapacity),
	}
	r := gin.New()
	r.GET("/v1/reviews", client.HandleListReviews)
	return fake, r
}

// The only upstream query for one listing request, parsed.
func reviewQuery(t *testing.T, fake *fakePostgREST, r *gin.Engine, target string) url.Values {
	t.Helper()
	before := len(fake.requests(http.MethodGet, "public_reviews"))
	if res := get(r, target); res.Code != http.StatusOK {
		t.Fatalf("%s answered %d: %s", target, res.Code, res.Body.String())
	}
	calls := fake.requests(http.MethodGet, "public_reviews")
	if len(calls) != before+1 {
		t.Fatalf("%s made %d upstream calls, want 1", target, len(calls)-before)
	}
	query, err := url.ParseQuery(calls[len(calls)-1].Query)
	if err != nil {
		t.Fatalf("upstream query does not parse: %v", err)
	}
	return query
}

// Offset paging is only stable over a total order, and ratings tie constantly:
// every sort has to end on the unique id or a review can land on two pages.
func TestReviewSortsAreTotalOrders(t *testing.T) {
	fake, r := reviewsRouter(t)

	cases := map[string]string{
		"":              "submitted_at.desc,id.desc",
		"&sort=newest":  "submitted_at.desc,id.desc",
		"&sort=oldest":  "submitted_at.asc,id.asc",
		"&sort=highest": "rating.desc,submitted_at.desc,id.desc",
		"&sort=lowest":  "rating.asc,submitted_at.desc,id.desc",
	}
	for suffix, want := range cases {
		query := reviewQuery(t, fake, r, "/v1/reviews?instructorSlug=shane-walsh"+suffix)
		if got := query.Get("order"); got != want {
			t.Errorf("sort %q ordered by %q, want %q", suffix, got, want)
		}
	}
}

// A star bucket is what the stars render: a 4.5 is a four-star review.
func TestReviewRatingFilterIsAStarBucket(t *testing.T) {
	fake, r := reviewsRouter(t)

	four := reviewQuery(t, fake, r, "/v1/reviews?instructorSlug=shane-walsh&rating=4")["rating"]
	if strings.Join(four, " ") != "gte.4 lt.5" {
		t.Errorf("rating=4 filtered %v, want [gte.4 lt.5]", four)
	}
	five := reviewQuery(t, fake, r, "/v1/reviews?instructorSlug=shane-walsh&rating=5")["rating"]
	if strings.Join(five, " ") != "gte.5" {
		t.Errorf("rating=5 filtered %v, want [gte.5]", five)
	}
	if none := reviewQuery(t, fake, r, "/v1/reviews?instructorSlug=shane-walsh")["rating"]; none != nil {
		t.Errorf("no rating filtered %v, want nothing", none)
	}
}

func TestReviewSourceFilter(t *testing.T) {
	fake, r := reviewsRouter(t)

	query := reviewQuery(t, fake, r, "/v1/reviews?instructorSlug=shane-walsh&source=planetterp&courseCode=cmsc132")
	if got := query.Get("source"); got != "eq.planetterp" {
		t.Errorf("source filtered %q, want eq.planetterp", got)
	}
	if got := query.Get("course_code"); got != "eq.CMSC132" {
		t.Errorf("course filter lost alongside source: %q", got)
	}
	if none := reviewQuery(t, fake, r, "/v1/reviews?instructorSlug=shane-walsh")["source"]; none != nil {
		t.Errorf("no source filtered %v, want nothing", none)
	}
}

// Each of these is a closed set; an open one would let a caller mint cache
// entries without limit. Rejected before anything reaches the database.
func TestReviewListingRejectsUnknownSortRatingAndSource(t *testing.T) {
	fake, r := reviewsRouter(t)

	for _, target := range []string{
		"/v1/reviews?instructorSlug=shane-walsh&sort=rating.desc",
		"/v1/reviews?instructorSlug=shane-walsh&sort=random",
		"/v1/reviews?instructorSlug=shane-walsh&rating=0",
		"/v1/reviews?instructorSlug=shane-walsh&rating=6",
		"/v1/reviews?instructorSlug=shane-walsh&rating=4.5",
		"/v1/reviews?instructorSlug=shane-walsh&source=ratemyprofessors",
	} {
		if res := get(r, target); res.Code != http.StatusBadRequest {
			t.Errorf("%s answered %d, want 400", target, res.Code)
		}
	}
	if calls := fake.requests(http.MethodGet, "public_reviews"); len(calls) != 0 {
		t.Fatalf("a rejected listing reached the database %d times", len(calls))
	}
}

/* ============================ department list =========================== */

// An empty department list can only come from a request that landed between
// the scraper's delete and insert. Caching it broke course search for hours, so
// it must be served uncached and the next request must go back to the database.
func TestEmptyDepartmentListIsNotCached(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := newFakePostgREST(t)
	client := SupabaseClient{
		Url:         fake.server.URL,
		Key:         "anon",
		cache:       NewLRUCache(defaultCacheCapacity),
		courseCache: NewLRUCache(courseCacheCapacity),
	}
	r := gin.New()
	r.GET("/v1/deptList", client.handleGetDepartments)

	fake.on(http.MethodGet, "departments", "[]")
	first := get(r, "/v1/deptList")
	if first.Code != http.StatusOK || first.Body.String() != "[]" {
		t.Fatalf("empty list not passed through: %d %q", first.Code, first.Body.String())
	}
	if cc := first.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("empty list must not be cached by browsers, got Cache-Control %q", cc)
	}

	full := `[{"dept_code":"CMSC","name":"Computer Science"}]`
	fake.on(http.MethodGet, "departments", full)
	if got := get(r, "/v1/deptList").Body.String(); got != full {
		t.Fatalf("empty list was served from cache: %q", got)
	}

	get(r, "/v1/deptList")
	if n := len(fake.requests(http.MethodGet, "departments")); n != 2 {
		t.Errorf("a full list should be cached: expected 2 upstream calls, got %d", n)
	}
}

// The review form's course picker reads this, so it must reach the view that
// includes past terms -- not `/sections`, which describes only the term being
// registered for -- and must be narrowed to one instructor.
func TestInstructorCoursesReadsRecentTermsForOneInstructor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := newFakePostgREST(t)
	fake.on(http.MethodGet, "instructor_recent_courses", `[{"course_code":"BSCI160","term":202608}]`)
	client := SupabaseClient{
		Url:         fake.server.URL,
		Key:         "anon",
		cache:       NewLRUCache(defaultCacheCapacity),
		courseCache: NewLRUCache(courseCacheCapacity),
	}
	r := gin.New()
	r.GET("/v1/instructors/courses", client.handleGetInstructorCourses)

	if res := get(r, "/v1/instructors/courses"); res.Code != http.StatusBadRequest {
		t.Fatalf("no instructorSlug answered %d, want 400", res.Code)
	}
	if calls := fake.requests(http.MethodGet, "instructor_recent_courses"); len(calls) != 0 {
		t.Fatal("an unnarrowed request reached the database")
	}

	res := get(r, "/v1/instructors/courses?instructorSlug=john-pepper")
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "BSCI160") {
		t.Fatalf("answered %d: %s", res.Code, res.Body.String())
	}
	calls := fake.requests(http.MethodGet, "instructor_recent_courses")
	if len(calls) != 1 {
		t.Fatalf("expected 1 upstream call, got %d", len(calls))
	}
	if !strings.Contains(calls[0].Query, "instructor_slug=eq.john-pepper") {
		t.Errorf("not filtered to the instructor: %s", calls[0].Query)
	}
	// Newest term first: the site takes the first course as its default.
	if !strings.Contains(calls[0].Query, "order=term.desc.nullsfirst%2Ccourse_code") {
		t.Errorf("not ordered newest term first: %s", calls[0].Query)
	}

	// Cached: a second request does not go upstream.
	get(r, "/v1/instructors/courses?instructorSlug=john-pepper")
	if calls := fake.requests(http.MethodGet, "instructor_recent_courses"); len(calls) != 1 {
		t.Errorf("second request was not served from cache: %d upstream calls", len(calls))
	}
}

// Before the view's migration, PostgREST answers 404. That must not be cached,
// or every professor's lookup stays broken for the TTL after the fix lands.
func TestInstructorCoursesDoesNotCacheAnUpstreamError(t *testing.T) {
	gin.SetMode(gin.TestMode)
	fake := newFakePostgREST(t)
	fake.onFunc(http.MethodGet, "instructor_recent_courses", func(recordedRequest) (int, string) {
		return http.StatusNotFound, `{"code":"PGRST205","message":"Could not find the table"}`
	})
	client := SupabaseClient{
		Url:         fake.server.URL,
		Key:         "anon",
		cache:       NewLRUCache(defaultCacheCapacity),
		courseCache: NewLRUCache(courseCacheCapacity),
	}
	r := gin.New()
	r.GET("/v1/instructors/courses", client.handleGetInstructorCourses)

	first := get(r, "/v1/instructors/courses?instructorSlug=john-pepper")
	if first.Code != http.StatusNotFound {
		t.Fatalf("answered %d, want the upstream 404", first.Code)
	}
	if got := first.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}

	fake.on(http.MethodGet, "instructor_recent_courses", `[{"course_code":"BSCI160","term":202608}]`)
	second := get(r, "/v1/instructors/courses?instructorSlug=john-pepper")
	if second.Code != http.StatusOK || !strings.Contains(second.Body.String(), "BSCI160") {
		t.Fatalf("the 404 was served from cache: %d %s", second.Code, second.Body.String())
	}
}
