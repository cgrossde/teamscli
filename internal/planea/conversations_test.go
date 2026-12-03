package planea

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// testConvClient builds a planea.Client whose HTTP requests are transparently
// redirected to the given test server. The token manager is pre-seeded with a
// cached token so GetToken never touches the keychain.
func testConvClient(ts *httptest.Server) *Client {
	tm := &TokenManager{
		profile: "test",
		cache:   make(map[string]cachedToken),
	}
	exp := time.Now().Add(24 * time.Hour)
	for _, s := range AllPlaneAScopes {
		tm.cache[s] = cachedToken{value: "test-token", expiresAt: exp}
	}
	stm := &SkypeTokenManager{tok: "test-skype", exp: exp}
	hc := &http.Client{
		Transport: &redirectTransport{base: ts.URL},
	}
	return &Client{tm: tm, stm: stm, hc: hc}
}

// redirectTransport replaces the scheme+host of every request with the test
// server URL so doRaw (which hard-codes teamsCloudBase) hits our stub.
type redirectTransport struct {
	base string
}

func (rt *redirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = "http"
	clone.URL.Host = strings.TrimPrefix(rt.base, "http://")
	return http.DefaultTransport.RoundTrip(clone)
}

// testSnapshotResponse is the CSA /me response returned by the test server so
// NewSnapshotManager.Refresh resolves region "emea" without disk I/O.
const testSnapshotResponse = `{"region":"emea","userDetails":{"mri":"8:orgid:test-user","tenantId":"test-tenant","displayName":"Test User"},"teams":[]}`

// makeTestHandler returns an HTTP handler that serves the CSA snapshot on
// /api/csa/... paths and convPage on all other paths.
func makeTestHandler(convPage string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		if strings.Contains(r.URL.Path, "/api/csa/") {
			w.Write([]byte(testSnapshotResponse))
			return
		}
		w.Write([]byte(convPage))
	}
}

// sampleConversationPage uses the real API shape verified against live chatsvc:
// - top-level "type": "Conversation" (not "threadtype")
// - discriminator is threadProperties.threadType
// - no top-level members array
// - 1:1 chats have productThreadType "OneToOneChat" with GUIDs encoded in ID
const sampleConversationPage = `{
  "conversations": [
    {
      "id": "19:abc123@thread.tacv2",
      "type": "Conversation",
      "threadProperties": {
        "threadType": "chat",
        "productThreadType": "Chat",
        "topic": "Project Alpha"
      },
      "lastMessage": {"sequenceId": 1710496800000}
    },
    {
      "id": "19:spacechannel@thread.tacv2",
      "type": "Conversation",
      "threadProperties": {
        "threadType": "space",
        "productThreadType": "Standard",
        "topic": "General"
      },
      "lastMessage": {}
    },
    {
      "id": "19:meeting_abc@thread.v2",
      "type": "Conversation",
      "threadProperties": {
        "threadType": "meeting",
        "productThreadType": "Meeting",
        "topic": "Standup"
      },
      "lastMessage": {}
    },
    {
      "id": "19:aaaa4f35ad96dc072ba993c6_bbbb4f809c5b87b40c997f57@unq.gbl.spaces",
      "type": "Conversation",
      "threadProperties": {
        "threadType": "chat",
        "productThreadType": "OneToOneChat",
        "topic": ""
      },
      "lastMessage": {}
    }
  ],
  "_metadata": {
    "backwardLink": "",
    "syncState": ""
  }
}`

func TestListAllConversations_Decodes(t *testing.T) {
	ts := httptest.NewServer(makeTestHandler(sampleConversationPage))
	defer ts.Close()

	c := testConvClient(ts)
	convs, err := ListAllConversations(context.Background(), c, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// The "space" entry is filtered; the 2 chats and the meeting chat remain.
	if len(convs) != 3 {
		t.Fatalf("got %d conversations, want 3", len(convs))
	}
	if convs[1].ProductType != "Meeting" || convs[1].Topic != "Standup" {
		t.Errorf("meeting chat = %+v, want Meeting/Standup", convs[1])
	}

	// First conversation: group chat with topic.
	alpha := convs[0]
	if alpha.ID != "19:abc123@thread.tacv2" {
		t.Errorf("alpha.ID = %q, want 19:abc123@thread.tacv2", alpha.ID)
	}
	if alpha.Topic != "Project Alpha" {
		t.Errorf("alpha.Topic = %q, want Project Alpha", alpha.Topic)
	}
	if alpha.ProductType != "Chat" {
		t.Errorf("alpha.ProductType = %q, want Chat", alpha.ProductType)
	}
	if alpha.LastMessage.IsZero() {
		t.Error("alpha.LastMessage should not be zero")
	}
	want := time.UnixMilli(1710496800000)
	if !alpha.LastMessage.Equal(want) {
		t.Errorf("alpha.LastMessage = %v, want %v", alpha.LastMessage, want)
	}

	// Last conversation: 1:1 DM — MRIs extracted from ID.
	dm := convs[2]
	if dm.ProductType != "OneToOneChat" {
		t.Errorf("dm.ProductType = %q, want OneToOneChat", dm.ProductType)
	}
	if len(dm.MemberMRIs) != 2 {
		t.Fatalf("dm.MemberMRIs count = %d, want 2", len(dm.MemberMRIs))
	}
	if !strings.HasPrefix(dm.MemberMRIs[0], "8:orgid:") {
		t.Errorf("dm.MemberMRIs[0] = %q, want 8:orgid: prefix", dm.MemberMRIs[0])
	}
}

func TestListAllConversations_FollowsBackwardLink(t *testing.T) {
	page1 := `{
  "conversations": [
    {"id":"19:first@thread.tacv2","type":"Conversation","threadProperties":{"threadType":"chat","productThreadType":"Chat","topic":"First Chat"},"lastMessage":{}}
  ],
  "_metadata": {
    "backwardLink": "https://teams.cloud.microsoft/api/chatsvc/emea/v1/users/ME/conversations?view=msnp24Equivalent&pageSize=500&syncToken=abc",
    "syncState": "abc"
  }
}`
	page2 := `{
  "conversations": [
    {"id":"19:second@thread.tacv2","type":"Conversation","threadProperties":{"threadType":"chat","productThreadType":"Chat","topic":"Second Chat"},"lastMessage":{}}
  ],
  "_metadata": {
    "backwardLink": "",
    "syncState": ""
  }
}`

	var requestCount int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/api/csa/") {
			w.Write([]byte(testSnapshotResponse))
			return
		}
		requestCount++
		if requestCount == 1 {
			w.Write([]byte(page1))
		} else {
			w.Write([]byte(page2))
		}
	}))
	defer ts.Close()

	c := testConvClient(ts)
	convs, err := ListAllConversations(context.Background(), c, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if requestCount != 2 {
		t.Errorf("expected 2 requests (followed backwardLink), got %d", requestCount)
	}
	if len(convs) != 2 {
		t.Errorf("got %d conversations, want 2", len(convs))
	}
	if convs[0].ID != "19:first@thread.tacv2" {
		t.Errorf("convs[0].ID = %q, want 19:first@thread.tacv2", convs[0].ID)
	}
	if convs[1].ID != "19:second@thread.tacv2" {
		t.Errorf("convs[1].ID = %q, want 19:second@thread.tacv2", convs[1].ID)
	}
}

func TestListAllConversations_HonoursMaxPages(t *testing.T) {
	pageBody := `{
  "conversations": [
    {"id":"19:loop@thread.tacv2","type":"Conversation","threadProperties":{"threadType":"chat","productThreadType":"Chat","topic":"Loop Chat"},"lastMessage":{}}
  ],
  "_metadata": {
    "backwardLink": "https://teams.cloud.microsoft/api/chatsvc/emea/v1/users/ME/conversations?view=msnp24Equivalent&pageSize=500&syncToken=loop",
    "syncState": "loop"
  }
}`

	var requestCount int
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/api/csa/") {
			w.Write([]byte(testSnapshotResponse))
			return
		}
		requestCount++
		w.Write([]byte(pageBody))
	}))
	defer ts.Close()

	c := testConvClient(ts)
	convs, err := ListAllConversations(context.Background(), c, "test")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if requestCount != maxConvPages {
		t.Errorf("expected exactly %d requests (maxConvPages), got %d", maxConvPages, requestCount)
	}
	if len(convs) != maxConvPages {
		t.Errorf("got %d conversations, want %d", len(convs), maxConvPages)
	}
}

func TestExtractOneToOneMRIs(t *testing.T) {
	cases := []struct {
		id   string
		want []string
	}{
		{
			id:   "19:aaa_bbb@unq.gbl.spaces",
			want: []string{"8:orgid:aaa", "8:orgid:bbb"},
		},
		{
			id:   "19:abc123@thread.tacv2",
			want: nil,
		},
	}
	for _, tc := range cases {
		got := extractOneToOneMRIs(tc.id)
		if len(got) != len(tc.want) {
			t.Errorf("extractOneToOneMRIs(%q) = %v, want %v", tc.id, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("extractOneToOneMRIs(%q)[%d] = %q, want %q", tc.id, i, got[i], tc.want[i])
			}
		}
	}
}
