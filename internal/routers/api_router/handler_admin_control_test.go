package api_router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
)

func newAdminTestContext(method, url, body string, uid int64) (*gin.Context, *httptest.ResponseRecorder) {
	w := httptest.NewRecorder()
	var req *http.Request
	if body != "" {
		req = httptest.NewRequest(method, url, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	} else {
		req = httptest.NewRequest(method, url, nil)
	}

	c, _ := gin.CreateTestContext(w)
	c.Request = req
	if uid > 0 {
		c.Set("user_token", &pkgapp.UserEntity{UID: uid})
	}
	return c, w
}

func newTestAdminHandler() (*AdminControlHandler, *app.App, *mocks.MockUserService) {
	mockUserSvc := new(mocks.MockUserService)
	svcs := &app.Services{
		UserService: mockUserSvc,
	}
	testApp := app.NewTestApp(svcs)
	// Set mock config values
	cfg := testApp.Config()
	cfg.User.AdminUID = 1
	cfg.WebGUI.FontSet = "Inter"

	wss := pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, testApp)
	return NewAdminControlHandler(testApp, wss), testApp, mockUserSvc
}

func TestAdminControlHandler_Config_Success(t *testing.T) {
	handler, _, mockUserSvc := newTestAdminHandler()
	c, w := newAdminTestContext("GET", "/api/webgui/config", "", 0)

	mockUserSvc.On("IsRegisterEnabled", mock.Anything).Return(true)

	handler.Config(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())

	var resp struct {
		Data dto.AdminWebGUIConfig `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "Inter", resp.Data.FontSet)
	assert.True(t, resp.Data.RegisterIsEnable)

	mockUserSvc.AssertExpectations(t)
}

func TestAdminControlHandler_Config_RegisterDisabled(t *testing.T) {
	handler, _, mockUserSvc := newTestAdminHandler()
	c, w := newAdminTestContext("GET", "/api/webgui/config", "", 0)

	mockUserSvc.On("IsRegisterEnabled", mock.Anything).Return(false)

	handler.Config(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())

	var resp struct {
		Data dto.AdminWebGUIConfig `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.False(t, resp.Data.RegisterIsEnable)

	mockUserSvc.AssertExpectations(t)
}

func TestAdminControlHandler_GetConfig_Success(t *testing.T) {
	handler, _, _ := newTestAdminHandler()
	c, w := newAdminTestContext("GET", "/api/admin/config", "", 1) // UID 1 is admin

	handler.GetConfig(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
}

func TestAdminControlHandler_GetConfig_Forbidden(t *testing.T) {
	handler, _, _ := newTestAdminHandler()
	c, w := newAdminTestContext("GET", "/api/admin/config", "", 2) // UID 2 is not admin

	handler.GetConfig(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.ErrorUserIsNotAdmin.Code())
}

func TestAdminControlHandler_GetSystemInfo_Success(t *testing.T) {
	handler, _, _ := newTestAdminHandler()
	c, w := newAdminTestContext("GET", "/api/admin/system/info", "", 1)

	handler.GetSystemInfo(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	assert.Contains(t, w.Body.String(), `"uptime"`)
}

func TestAdminControlHandler_GC_Success(t *testing.T) {
	handler, _, _ := newTestAdminHandler()
	c, w := newAdminTestContext("GET", "/api/admin/gc", "", 1)

	handler.GC(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	assert.Contains(t, w.Body.String(), "Manual GC completed")
}

func TestAdminControlHandler_Upgrade_InvalidVersion(t *testing.T) {
	handler, _, _ := newTestAdminHandler()
	// Test with invalid version format
	c, w := newAdminTestContext("GET", "/api/admin/upgrade?version=../../invalid", "", 1)

	handler.Upgrade(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.ErrorInvalidParams.Code())
	assert.Contains(t, w.Body.String(), "invalid version format")
}

func TestAdminControlHandler_GetConfig_WithSecurityFields(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	cfg := testApp.Config()
	cfg.Security.WebGUILoginTokenExpiry = "14d"
	bindIP := false
	cfg.Security.WebGUILoginTokenBindIP = &bindIP
	cfg.Server.CustomResponseHeaders = map[string]string{
		"X-Test-Get": "GetValue",
	}

	c, w := newAdminTestContext("GET", "/api/admin/config", "", 1)
	handler.GetConfig(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())

	var resp struct {
		Data dto.AdminConfig `json:"data"`
	}
	json.Unmarshal(w.Body.Bytes(), &resp)
	assert.Equal(t, "14d", *resp.Data.WebGUILoginTokenExpiry)
	assert.Equal(t, false, *resp.Data.WebGUILoginTokenBindIP)
	assert.NotNil(t, resp.Data.CustomResponseHeaders)
	assert.Equal(t, "GetValue", (*resp.Data.CustomResponseHeaders)["X-Test-Get"])
}

func TestAdminControlHandler_UpdateConfig_Success(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	cfg := testApp.Config()

	// Create mock config file for Save() to succeed
	tempFile, err := os.CreateTemp("", "config_test_*.yaml")
	assert.NoError(t, err)
	defer os.Remove(tempFile.Name())
	cfg.File = tempFile.Name()

	reqBody := `{"webguiLoginTokenExpiry":"30d","webguiLoginTokenBindIp":false,"customResponseHeaders":{"X-Test-Update":"UpdateValue"}}`
	c, w := newAdminTestContext("POST", "/api/admin/config", reqBody, 1)

	handler.UpdateConfig(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	assert.Equal(t, "30d", cfg.Security.WebGUILoginTokenExpiry)
	assert.Equal(t, false, *cfg.Security.WebGUILoginTokenBindIP)
	assert.Equal(t, "UpdateValue", cfg.Server.CustomResponseHeaders["X-Test-Update"])
}

func TestAdminControlHandler_UpdateConfig_InvalidExpiry(t *testing.T) {
	handler, _, _ := newTestAdminHandler()

	reqBody := `{"webguiLoginTokenExpiry":"invalid_duration"}`
	c, w := newAdminTestContext("POST", "/api/admin/config", reqBody, 1)

	handler.UpdateConfig(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.ErrorInvalidParams.Code())
	assert.Contains(t, w.Body.String(), "webguiLoginTokenExpiry format invalid")
}

// ---------------------------------------------------------------------------
// Note history retention setting (note-history-keep-versions)
// ---------------------------------------------------------------------------

// setupNoteKeepConfigFile points the config at a real file with the given YAML, as UpdateConfig saves to it.
// setupNoteKeepConfigFile 把设置指到一个内容为给定 YAML 的真实文件，因为 UpdateConfig 会存回文件。
func setupNoteKeepConfigFile(t *testing.T, testApp *app.App, yaml string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	assert.NoError(t, os.WriteFile(path, []byte(yaml), 0644))
	testApp.Config().File = path
	return path
}

func updateNoteKeep(t *testing.T, handler *AdminControlHandler, body string) map[string]any {
	t.Helper()
	c, w := newAdminTestContext("POST", "/api/admin/config", body, 1)
	handler.UpdateConfig(c)
	assert.Equal(t, http.StatusOK, w.Code)
	return decodeRes(t, w)
}

func stringsOf(v any) []string {
	var out []string
	if list, ok := v.([]any); ok {
		for _, item := range list {
			out = append(out, item.(string))
		}
	}
	return out
}

func TestAdminControlHandler_UpdateConfig_NoteHistoryKeepRejectsInvalidValues(t *testing.T) {
	for _, body := range []string{`{"noteHistoryKeepVersions":50}`, `{"noteHistoryKeepVersions":1}`, `{"noteHistoryKeepVersions":-1}`} {
		handler, testApp, _ := newTestAdminHandler()
		const original = "app:\n  history-keep-versions: 100\n"
		path := setupNoteKeepConfigFile(t, testApp, original)

		res := updateNoteKeep(t, handler, body)

		assert.Equal(t, float64(code.ErrorInvalidParams.Code()), res["code"], body)
		saved, err := os.ReadFile(path)
		assert.NoError(t, err)
		assert.Equal(t, original, string(saved), "config file must stay untouched for %s", body)
		assert.Nil(t, testApp.Config().App.NoteHistoryKeepVersions, "in-memory config must stay untouched for %s", body)
	}
}

func TestAdminControlHandler_UpdateConfig_NoteHistoryKeepAcceptsZeroAndHundredPlus(t *testing.T) {
	for _, tc := range []struct {
		body string
		want string
	}{
		{`{"noteHistoryKeepVersions":0}`, "note-history-keep-versions: 0"},
		{`{"noteHistoryKeepVersions":100}`, "note-history-keep-versions: 100"},
		{`{"noteHistoryKeepVersions":300}`, "note-history-keep-versions: 300"},
	} {
		handler, testApp, _ := newTestAdminHandler()
		legacy := 100
		testApp.Config().App.HistoryKeepVersions = &legacy
		path := setupNoteKeepConfigFile(t, testApp, "app:\n  history-keep-versions: 100\n")

		res := updateNoteKeep(t, handler, tc.body)

		assert.Equal(t, float64(code.Success.Code()), res["code"], tc.body)
		saved, _ := os.ReadFile(path)
		assert.Contains(t, string(saved), tc.want)
		assert.Contains(t, string(saved), "\n    history-keep-versions: 100\n", "legacy key must not change")
	}
}

func TestAdminControlHandler_UpdateConfig_OtherFieldsDoNotWriteNoteHistoryKey(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	legacy := 300
	testApp.Config().App.HistoryKeepVersions = &legacy
	path := setupNoteKeepConfigFile(t, testApp, "app:\n  history-keep-versions: 300\n")

	res := updateNoteKeep(t, handler, `{"historySaveDelay":"20s"}`)

	assert.Equal(t, float64(code.Success.Code()), res["code"])
	saved, _ := os.ReadFile(path)
	assert.NotContains(t, string(saved), "note-history-keep-versions")
	assert.Contains(t, string(saved), "\n    history-keep-versions: 300\n")
	data := res["data"].(map[string]any)
	assert.NotContains(t, data, "restartRequired")
	assert.NotContains(t, data, "retentionImpacts")
	keep, source := testApp.NoteHistoryKeep()
	assert.Equal(t, 100, keep, "running policy is whatever the service resolved at startup")
	assert.Equal(t, app.NoteHistoryKeepSourceInherited, source)
}

func TestAdminControlHandler_UpdateConfig_NoteHistoryKeepUnlimitedToFiniteListsBothImpacts(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	testApp.SetNoteHistoryKeepForTest(0, app.NoteHistoryKeepSourceExplicit)
	testApp.Config().App.SoftDeleteRetentionTime = "90d"
	setupNoteKeepConfigFile(t, testApp, "app:\n  note-history-keep-versions: 0\n")

	res := updateNoteKeep(t, handler, `{"noteHistoryKeepVersions":300}`)

	assert.Equal(t, float64(code.Success.Code()), res["code"])
	data := res["data"].(map[string]any)
	assert.Equal(t, []string{"noteHistoryKeepVersions"}, stringsOf(data["restartRequired"]))
	assert.Equal(t, []string{"note_history_versions", "recycle_bin_items"}, stringsOf(data["retentionImpacts"]))
	assert.EqualValues(t, 300, data["noteHistoryKeepVersions"])

	// The running policy does not change until a restart
	// 重启前执行中的政策不会改变
	keep, _ := testApp.NoteHistoryKeep()
	assert.Equal(t, 0, keep)
}

func TestAdminControlHandler_UpdateConfig_NoteHistoryKeepUnlimitedToFiniteWithoutRecycleRetention(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	testApp.SetNoteHistoryKeepForTest(0, app.NoteHistoryKeepSourceExplicit)
	testApp.Config().App.SoftDeleteRetentionTime = "0"
	setupNoteKeepConfigFile(t, testApp, "app:\n  note-history-keep-versions: 0\n")

	data := updateNoteKeep(t, handler, `{"noteHistoryKeepVersions":300}`)["data"].(map[string]any)

	assert.Equal(t, []string{"note_history_versions"}, stringsOf(data["retentionImpacts"]))
}

func TestAdminControlHandler_UpdateConfig_NoteHistoryKeepFiniteToUnlimitedListsNoImpacts(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	testApp.SetNoteHistoryKeepForTest(300, app.NoteHistoryKeepSourceExplicit)
	testApp.Config().App.SoftDeleteRetentionTime = "90d"
	setupNoteKeepConfigFile(t, testApp, "app:\n  note-history-keep-versions: 300\n")

	data := updateNoteKeep(t, handler, `{"noteHistoryKeepVersions":0}`)["data"].(map[string]any)

	assert.Equal(t, []string{"noteHistoryKeepVersions"}, stringsOf(data["restartRequired"]))
	assert.NotContains(t, data, "retentionImpacts")
}

func TestAdminControlHandler_UpdateConfig_NoteHistoryKeepLoweringFiniteListsOnlyVersions(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	testApp.SetNoteHistoryKeepForTest(300, app.NoteHistoryKeepSourceExplicit)
	testApp.Config().App.SoftDeleteRetentionTime = "90d"
	setupNoteKeepConfigFile(t, testApp, "app:\n  note-history-keep-versions: 300\n")

	data := updateNoteKeep(t, handler, `{"noteHistoryKeepVersions":200}`)["data"].(map[string]any)

	assert.Equal(t, []string{"note_history_versions"}, stringsOf(data["retentionImpacts"]))
}

func TestAdminControlHandler_UpdateConfig_NoteHistoryKeepRaisingFiniteListsNoImpacts(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	testApp.SetNoteHistoryKeepForTest(300, app.NoteHistoryKeepSourceExplicit)
	setupNoteKeepConfigFile(t, testApp, "app:\n  note-history-keep-versions: 300\n")

	data := updateNoteKeep(t, handler, `{"noteHistoryKeepVersions":500}`)["data"].(map[string]any)

	assert.Equal(t, []string{"noteHistoryKeepVersions"}, stringsOf(data["restartRequired"]))
	assert.NotContains(t, data, "retentionImpacts")
}

func TestAdminControlHandler_GetConfig_NoteHistoryKeepInheritedAndExplicit(t *testing.T) {
	handler, testApp, _ := newTestAdminHandler()
	legacy := 300
	testApp.Config().App.HistoryKeepVersions = &legacy

	c, w := newAdminTestContext("GET", "/api/admin/config", "", 1)
	handler.GetConfig(c)
	data := decodeRes(t, w)["data"].(map[string]any)
	assert.EqualValues(t, 300, data["noteHistoryKeepVersions"])
	assert.Equal(t, "inherited", data["noteHistoryKeepVersionsSource"])
	assert.EqualValues(t, 300, data["historyKeepVersions"])

	zero := 0
	testApp.Config().App.NoteHistoryKeepVersions = &zero
	c, w = newAdminTestContext("GET", "/api/admin/config", "", 1)
	handler.GetConfig(c)
	data = decodeRes(t, w)["data"].(map[string]any)
	assert.EqualValues(t, 0, data["noteHistoryKeepVersions"])
	assert.Equal(t, "explicit", data["noteHistoryKeepVersionsSource"])
	assert.EqualValues(t, 300, data["historyKeepVersions"], "system file history setting stays independent")
}
