package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/lxzan/gws"
	"go.uber.org/zap"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSystemFileAuthorizationEncoding(t *testing.T) {
	for _, pv := range []int{0, 1, 2} {
		data := map[string]interface{}{"version": "v", "gitTag": "tag", "buildTime": "time", "changelog": "log"}
		original, _ := json.Marshal(data)
		addSystemFileNegotiation(data, pv, 52428800)
		encoded, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if pv < 2 && string(encoded) != string(original) {
			t.Fatal("legacy bytes changed")
		}
		if pv >= 2 && (data["systemFileSync"] != true || data["systemFileUnitMaxSize"] != int64(52428800)) {
			t.Fatal(data)
		}
	}
}

// Exercise the real Authorization handler, response encoder and WebSocket transport.
func TestSystemFileAuthorizationHandshake(t *testing.T) {
	for _, pv := range []int{0, 1, 2} {
		t.Run(fmt.Sprint(pv), func(t *testing.T) {
			host := &systemHandshakeApp{}
			server := NewWebsocketServer(WSConfig{}, host)
			server.UseUserVerify(func(_ *WebsocketClient, uid int64) (*UserSelectEntity, error) {
				return &UserSelectEntity{Nickname: "test"}, nil
			})
			router := gin.New()
			router.GET("/ws", server.Run())
			httpServer := httptest.NewServer(router)
			defer httpServer.Close()
			events := &systemHandshakeEvents{messages: make(chan []byte, 4)}
			conn, _, err := gws.NewClient(events, &gws.ClientOption{Addr: strings.Replace(httpServer.URL, "http://", "ws://", 1) + "/ws?client=obsidian&lang=en&pv=" + fmt.Sprint(pv)})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.NetConn().Close()
			go conn.ReadLoop()
			token, err := NewTokenManager(TokenConfig{SecretKey: host.GetAuthTokenKey(), Expiry: time.Hour}).Generate(1, "test", "", 0, "")
			if err != nil {
				t.Fatal(err)
			}
			if err = conn.WriteMessage(gws.OpcodeText, []byte("Authorization|"+token)); err != nil {
				t.Fatal(err)
			}
			select {
			case raw := <-events.messages:
				if !strings.HasPrefix(string(raw), "Authorization|") {
					t.Fatalf("unexpected frame: %s", raw)
				}
				var response struct {
					Data map[string]any `json:"data"`
				}
				if err = json.Unmarshal(bytes.SplitN(raw, []byte("|"), 2)[1], &response); err != nil {
					t.Fatal(err)
				}
				if pv < 2 {
					expected := []byte(`Authorization|{"code":1,"status":true,"message":"Success","data":{"buildTime":"time","changelog":"log","gitTag":"tag","version":"v"}}`)
					if !bytes.Equal(raw, expected) {
						t.Fatalf("legacy frame changed\nwant %s\ngot  %s", expected, raw)
					}
				} else if response.Data["systemFileSync"] != true || response.Data["systemFileUnitMaxSize"] != float64(52428800) {
					t.Fatal(response.Data)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("authorization timed out")
			}
		})
	}
}

type systemHandshakeApp struct{ AppContainer }

func (*systemHandshakeApp) Logger() *zap.Logger     { return zap.NewNop() }
func (*systemHandshakeApp) IsProductionMode() bool  { return false }
func (*systemHandshakeApp) IsReturnSuccess() bool   { return true }
func (*systemHandshakeApp) GetAuthTokenKey() string { return "system-file-test-key" }
func (*systemHandshakeApp) Version() VersionInfo {
	return VersionInfo{Version: "v", GitTag: "tag", BuildTime: "time", Changelog: "log"}
}
func (*systemHandshakeApp) SyncChunkNums() (int, int)   { return 10, 10 }
func (*systemHandshakeApp) PipelineWindows() (int, int) { return 1, 1 }
func (*systemHandshakeApp) SystemFileSyncLimit() int64  { return 52428800 }
func (*systemHandshakeApp) SubmitTask(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}
func (*systemHandshakeApp) SubmitTaskAsync(ctx context.Context, fn func(context.Context) error) error {
	return fn(ctx)
}

type systemHandshakeEvents struct {
	gws.BuiltinEventHandler
	messages chan []byte
}

func (e *systemHandshakeEvents) OnMessage(_ *gws.Conn, m *gws.Message) {
	defer m.Close()
	e.messages <- append([]byte(nil), m.Bytes()...)
}
