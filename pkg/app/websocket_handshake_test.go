package app

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lxzan/gws"
)

func TestWebsocketAuthorizationAfterGinContextReuse(t *testing.T) {
	host := &systemHandshakeApp{}
	server := NewWebsocketServer(WSConfig{}, host)
	type identity struct{ client, agent, ip string }
	verified := make(chan identity, 1)
	server.UseTokenVerify(func(_ context.Context, _, _ int64, _, client, _, _, agent, ip string) (string, string, error) {
		verified <- identity{client, agent, ip}
		return "", "", nil
	})
	server.UseUserVerify(func(_ *WebsocketClient, _ int64) (*UserSelectEntity, error) {
		return &UserSelectEntity{Nickname: "test"}, nil
	})
	for _, tc := range []struct{ name, header, want string }{
		{"query", "", "ObsidianPlugin"},
		{"header takes priority", "desktop", "desktop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			router := gin.New()
			reused := make(chan struct{})
			upgrade := server.Run()
			router.GET("/health", func(c *gin.Context) {})
			router.GET("/ws", func(c *gin.Context) {
				c.Request.Header.Set("x-client", tc.header)
				c.Request.Header.Set("User-Agent", "original-agent")
				c.Request.RemoteAddr = "192.0.2.1:1234"
				upgrade(c)
				// Re-enter the router with an unrelated request to reset Gin's query
				// cache deterministically, without depending on sync.Pool scheduling.
				c.Request = httptest.NewRequest("GET", "/health", nil)
				c.Request.RemoteAddr = "192.0.2.2:4321"
				router.HandleContext(c)
				close(reused)
			})
			httpServer := httptest.NewServer(router)
			defer httpServer.Close()
			events := &systemHandshakeEvents{messages: make(chan []byte, 4)}
			conn, _, err := gws.NewClient(events, &gws.ClientOption{
				Addr: strings.Replace(httpServer.URL, "http://", "ws://", 1) + "/ws?client=ObsidianPlugin",
			})
			if err != nil {
				t.Fatal(err)
			}
			defer server.WaitAllClosed(3 * time.Second)
			defer conn.NetConn().Close()
			go conn.ReadLoop()
			token, err := NewTokenManager(TokenConfig{SecretKey: host.GetAuthTokenKey(), Expiry: time.Hour}).Generate(1, "test", "", 0, "")
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-reused:
			case <-time.After(3 * time.Second):
				t.Fatal("upgrade did not finish")
			}
			if err := conn.WriteMessage(gws.OpcodeText, []byte("Authorization|"+token)); err != nil {
				t.Fatal(err)
			}
			select {
			case raw := <-events.messages:
				if !strings.HasPrefix(string(raw), "Authorization|") || !strings.Contains(string(raw), `"status":true`) {
					t.Fatalf("unexpected authorization response: %s", raw)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("authorization timed out")
			}
			select {
			case got := <-verified:
				if want := (identity{tc.want, "original-agent", "192.0.2.1"}); got != want {
					t.Fatalf("verification received %+v, want %+v", got, want)
				}
			default:
				t.Fatal("token verifier was not called")
			}
		})
	}
}
