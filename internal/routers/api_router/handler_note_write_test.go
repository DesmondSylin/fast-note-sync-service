package api_router

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/testutil/syncfixture"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/stretchr/testify/require"
)

func TestNoteWriteBodyIntegrity(t *testing.T) {
	db := syncfixture.New(t)
	h := NewNoteHandler(db.App, pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, db.App))
	r := gin.New()
	r.POST("/api/note", func(c *gin.Context) { c.Set("user_token", &pkgapp.UserEntity{UID: 1}) }, h.CreateOrUpdate)
	post := func(contentType, body string, want int, content string) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/api/note?vault=T&path=a.md", strings.NewReader(body))
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		assertResponseCode(t, w, want)
		n, err := db.Notes.GetByPathHash(t.Context(), util.EncodeHash32("a.md"), 1, 1)
		require.NoError(t, err)
		require.Equal(t, content, n.Content)
		require.Equal(t, util.EncodeHash32(content), n.ContentHash)
	}
	post("application/json", `{"vault":"T","path":"a.md","content":"V3"}`, code.Success.Code(), "V3")
	for _, ct := range []string{"text/plain", "text/html", ""} {
		post(ct, "V1", code.ErrorInvalidParams.Code(), "V3")
	}
	post("application/json", `{"content":`, code.ErrorInvalidParams.Code(), "V3")
	post("application/json", `{"vault":"T","path":"a.md","content":"V4"}`, code.Success.Code(), "V4")
	// A bodyless query-only POST still binds the default empty content.
	post("", "", code.Success.Code(), "")
}
