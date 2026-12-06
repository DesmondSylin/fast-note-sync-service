package api_router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/go-playground/locales/en"
	ut "github.com/go-playground/universal-translator"
	"github.com/haierkeys/fast-note-sync-service/internal/app"
	"github.com/haierkeys/fast-note-sync-service/internal/domain"
	domainmocks "github.com/haierkeys/fast-note-sync-service/internal/domain/mocks"
	"github.com/haierkeys/fast-note-sync-service/internal/dto"
	"github.com/haierkeys/fast-note-sync-service/internal/service"
	svcmocks "github.com/haierkeys/fast-note-sync-service/internal/service/mocks"
	pkgapp "github.com/haierkeys/fast-note-sync-service/pkg/app"
	"github.com/haierkeys/fast-note-sync-service/pkg/code"
	"github.com/haierkeys/fast-note-sync-service/pkg/util"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// newNoteHistoryTestContext creates a gin.Context suitable for NoteHistoryHandler tests.
func newNoteHistoryTestContext(method, url, body string, uid int64) (*gin.Context, *httptest.ResponseRecorder) {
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

func newTestNoteHistoryHandler(historySvc *svcmocks.MockNoteHistoryService) *NoteHistoryHandler {
	testApp := app.NewTestApp(&app.Services{
		NoteHistoryService: historySvc,
	})
	wss := pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, testApp)
	return NewNoteHistoryHandler(testApp, wss)
}

// TestNoteHistoryHandler_Get_Success verifies successful history fetch
func TestNoteHistoryHandler_Get_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockNoteHistoryService)

	mockData := &dto.NoteHistoryDTO{
		ID:      10,
		NoteID:  1,
		Path:    "note1.md",
		Content: "old content",
	}

	mockSvc.On("Get", mock.Anything, int64(1), int64(10)).Return(mockData, nil)

	handler := newTestNoteHistoryHandler(mockSvc)
	c, w := newNoteHistoryTestContext("GET", "/api/note/history?id=10", "", 1)

	handler.Get(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

// TestNoteHistoryHandler_List_Success verifies successful history list fetch
func TestNoteHistoryHandler_List_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockNoteHistoryService)

	listData := []*dto.NoteHistoryNoContentDTO{
		{ID: 10, NoteID: 1, Path: "note1.md"},
		{ID: 11, NoteID: 1, Path: "note1.md"},
	}

	mockSvc.On("List", mock.Anything, int64(1), mock.AnythingOfType("*dto.NoteHistoryListRequest"), mock.AnythingOfType("*app.Pager")).
		Return(listData, int64(2), nil)

	handler := newTestNoteHistoryHandler(mockSvc)
	c, w := newNoteHistoryTestContext("GET", "/api/note/histories?vault=main&path=note1.md", "", 1)

	handler.List(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

// TestNoteHistoryHandler_Restore_Success verifies successful restore from history
func TestNoteHistoryHandler_Restore_Success(t *testing.T) {
	mockSvc := new(svcmocks.MockNoteHistoryService)

	restoredNote := &dto.NoteDTO{ID: 1, Path: "note1.md", Action: ""}
	mockSvc.On("RestoreFromHistory", mock.Anything, int64(1), int64(10)).
		Return(restoredNote, nil)

	handler := newTestNoteHistoryHandler(mockSvc)
	body := `{"vault":"main", "historyId":10}`
	c, w := newNoteHistoryTestContext("PUT", "/api/note/history/restore", body, 1)

	handler.Restore(c)

	assert.Equal(t, http.StatusOK, w.Code)
	assertResponseCode(t, w, code.Success.Code())
	mockSvc.AssertExpectations(t)
}

// ---------------------------------------------------------------------------
// GET /api/note/histories/cursor
//
// These tests run the real noteHistoryService over mocked repositories, so the batch size cap, cursor
// validation, recycle bin lookup and "note not found" behaviour are the actual service behaviour.
// 这些测试以真实的 noteHistoryService 搭配 mock repository，所以每批笔数上限、cursor 验证、回收桶查询与
// 「笔记不存在」都是服务的实际行为。
// ---------------------------------------------------------------------------

type cursorFixture struct {
	handler *NoteHistoryHandler
	history *domainmocks.MockNoteHistoryRepository
	notes   *domainmocks.MockNoteRepository
}

func newCursorFixture(t *testing.T) *cursorFixture {
	t.Helper()
	f := &cursorFixture{
		history: &domainmocks.MockNoteHistoryRepository{},
		notes:   &domainmocks.MockNoteRepository{},
	}
	vaults := &svcmocks.MockVaultService{}
	vaults.On("MustGetID", mock.Anything, int64(1), "main").Return(int64(1), nil)

	historySvc := service.NewNoteHistoryService(f.history, f.notes, nil, vaults, nil, nil, nil, nil, zap.NewNop(),
		&service.AppServiceConfig{NoteHistoryKeepVersions: 100})
	testApp := app.NewTestApp(&app.Services{NoteHistoryService: historySvc, VaultService: vaults})
	f.handler = NewNoteHistoryHandler(testApp, pkgapp.NewWebsocketServer(pkgapp.WSConfig{}, testApp))
	return f
}

// withNote makes the note lookup succeed for the given recycle flag, returning note ID 7.
// withNote 让指定回收桶旗标下的笔记查询成功，回传笔记 ID 7。
func (f *cursorFixture) withNote(isRecycle bool) {
	f.notes.On("GetByPathHashIncludeRecycle", mock.Anything, util.EncodeHash32("a.md"), int64(1), int64(1), isRecycle).
		Return(&domain.Note{ID: 7, VaultID: 1, Path: "a.md"}, nil)
}

// versionsDesc builds `count` metadata rows with versions from..from-count+1 (IDs = 1000 + version).
// versionsDesc 建立 `count` 笔 metadata，版本号从 from 递减（ID = 1000 + 版本号）。
func versionsDesc(from, count int) []*domain.NoteHistory {
	rows := make([]*domain.NoteHistory, 0, count)
	for v := from; v > from-count; v-- {
		rows = append(rows, &domain.NoteHistory{ID: int64(1000 + v), NoteID: 7, Version: int64(v), Path: "a.md", CreatedAt: time.Now()})
	}
	return rows
}

func (f *cursorFixture) get(t *testing.T, query string) map[string]any {
	t.Helper()
	c, w := newNoteHistoryTestContext("GET", "/api/note/histories/cursor?vault=main&path=a.md"+query, "", 1)
	f.handler.ListCursor(c)
	assert.Equal(t, http.StatusOK, w.Code)
	return decodeRes(t, w)
}

func TestNoteHistoryHandler_ListCursor_FirstBatchHasMoreAndNextCursor(t *testing.T) {
	f := newCursorFixture(t)
	f.withNote(false)
	// 45 versions: the repository returns limit+1 = 21 rows for the first batch
	// 45 个版本：第一批 repository 回传 limit+1 = 21 笔
	f.history.On("ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), int64(0), 20, int64(1)).
		Return(versionsDesc(45, 21), nil)

	res := f.get(t, "")

	assert.Equal(t, float64(code.Success.Code()), res["code"])
	data := res["data"].(map[string]any)
	list := data["list"].([]any)
	assert.Len(t, list, 20)
	assert.Equal(t, true, data["hasMore"])
	assert.Equal(t, "26_1026", data["nextCursor"], "continues from the 20th (oldest served) row")
	assert.EqualValues(t, 45, list[0].(map[string]any)["version"])
	assert.EqualValues(t, 26, list[19].(map[string]any)["version"])
	assert.NotContains(t, data, "total")
	assert.NotContains(t, data, "totalRows")
	assert.NotContains(t, list[0].(map[string]any), "content", "metadata only")
	assert.NotContains(t, list[0].(map[string]any), "diffs", "metadata only")
}

func TestNoteHistoryHandler_ListCursor_LastBatchHasNoMore(t *testing.T) {
	f := newCursorFixture(t)
	f.withNote(false)
	f.history.On("ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(6), int64(1006), int64(0), 20, int64(1)).
		Return(versionsDesc(5, 5), nil)

	res := f.get(t, "&cursor=6_1006")

	data := res["data"].(map[string]any)
	assert.Len(t, data["list"].([]any), 5)
	assert.Equal(t, false, data["hasMore"])
	assert.Equal(t, "", data["nextCursor"])
}

func TestNoteHistoryHandler_ListCursor_EmptyListIsNotNull(t *testing.T) {
	f := newCursorFixture(t)
	f.withNote(false)
	f.history.On("ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), int64(0), 20, int64(1)).
		Return([]*domain.NoteHistory{}, nil)

	data := f.get(t, "")["data"].(map[string]any)

	assert.NotNil(t, data["list"], "an empty list must be [] so clients can iterate it")
	assert.Len(t, data["list"].([]any), 0)
	assert.Equal(t, false, data["hasMore"])
}

func TestNoteHistoryHandler_ListCursor_LimitIsCappedAtOneHundred(t *testing.T) {
	f := newCursorFixture(t)
	f.withNote(false)
	f.history.On("ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), int64(0), 100, int64(1)).
		Return(versionsDesc(300, 101), nil)

	data := f.get(t, "&limit=500")["data"].(map[string]any)

	assert.Len(t, data["list"].([]any), 100)
	assert.Equal(t, true, data["hasMore"])
	f.history.AssertCalled(t, "ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), int64(0), 100, int64(1))
}

func TestNoteHistoryHandler_ListCursor_NonPositiveLimitUsesDefault(t *testing.T) {
	for _, limit := range []string{"0", "-5"} {
		f := newCursorFixture(t)
		f.withNote(false)
		f.history.On("ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), int64(0), 20, int64(1)).
			Return(versionsDesc(3, 3), nil)

		f.get(t, "&limit="+limit)

		f.history.AssertCalled(t, "ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), int64(0), 20, int64(1))
	}
}

func TestNoteHistoryHandler_ListCursor_InvalidCursorIsRejectedBeforeAnyQuery(t *testing.T) {
	for _, cursor := range []string{"abc", "1", "1_", "_1", "x_1", "1_x", "0_5", "5_0", "-1_3", "1_2_3", "1.5_2"} {
		f := newCursorFixture(t)

		res := f.get(t, "&cursor="+url.QueryEscape(cursor))

		assert.Equal(t, float64(code.ErrorInvalidParams.Code()), res["code"], "cursor %q", cursor)
		f.history.AssertNotCalled(t, "ListMetaByNoteIDCursor", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
		f.notes.AssertNotCalled(t, "GetByPathHashIncludeRecycle", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
	}
}

func TestNoteHistoryHandler_ListCursor_BeforeIsPassedToTheRepository(t *testing.T) {
	f := newCursorFixture(t)
	f.withNote(false)
	before := time.Date(2026, 11, 2, 0, 0, 0, 0, time.Local).UnixMilli()
	f.history.On("ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), before, 20, int64(1)).
		Return(versionsDesc(10, 10), nil)

	res := f.get(t, fmt.Sprintf("&before=%d", before))

	assert.Equal(t, float64(code.Success.Code()), res["code"])
	f.history.AssertCalled(t, "ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), before, 20, int64(1))
}

func TestNoteHistoryHandler_ListCursor_IsRecycleListsRecycleBinNote(t *testing.T) {
	f := newCursorFixture(t)
	f.withNote(true) // only matches when the lookup asks for the recycle bin
	f.history.On("ListMetaByNoteIDCursor", mock.Anything, int64(7), int64(0), int64(0), int64(0), 20, int64(1)).
		Return(versionsDesc(4, 4), nil)

	res := f.get(t, "&isRecycle=true")

	assert.Equal(t, float64(code.Success.Code()), res["code"])
	assert.Len(t, res["data"].(map[string]any)["list"].([]any), 4)
}

func TestNoteHistoryHandler_ListCursor_PermanentlyDeletedNoteIsNotFound(t *testing.T) {
	f := newCursorFixture(t)
	// A permanently deleted note has Rename = 2, so the recycle bin lookup finds nothing
	// 永久删除的笔记 Rename = 2，所以回收桶查询什么都找不到
	f.notes.On("GetByPathHashIncludeRecycle", mock.Anything, util.EncodeHash32("a.md"), int64(1), int64(1), true).
		Return(nil, gorm.ErrRecordNotFound)

	res := f.get(t, "&isRecycle=true")

	assert.Equal(t, float64(code.ErrorNoteNotFound.Code()), res["code"])
	f.history.AssertNotCalled(t, "ListMetaByNoteIDCursor", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything)
}

func TestNoteHistoryHandler_ListCursor_RequiresVaultAndPath(t *testing.T) {
	f := newCursorFixture(t)
	c, w := newNoteHistoryTestContext("GET", "/api/note/histories/cursor?vault=main", "", 1)
	// Validation errors are translated with the translator the language middleware normally provides
	// 验证错误会用语言中间件平常提供的翻译器翻译
	locale := en.New()
	trans, _ := ut.New(locale, locale).GetTranslator("en")
	c.Set("trans", trans)

	f.handler.ListCursor(c)

	assertResponseCode(t, w, code.ErrorInvalidParams.Code())
}

func TestNoteHistoryHandler_ListCursor_RequiresLogin(t *testing.T) {
	f := newCursorFixture(t)
	c, w := newNoteHistoryTestContext("GET", "/api/note/histories/cursor?vault=main&path=a.md", "", 0)

	f.handler.ListCursor(c)

	assertResponseCode(t, w, code.ErrorInvalidUserAuthToken.Code())
}

// The legacy page-number list keeps its request parameters and response format (list + pager with a total).
// 旧的页码分页列表维持原有的请求参数与回应格式（list 加上带总数的 pager）。
func TestNoteHistoryHandler_List_LegacyResponseFormatUnchanged(t *testing.T) {
	f := newCursorFixture(t)
	f.withNote(false)
	rows := versionsDesc(45, 20)
	f.history.On("ListByNoteID", mock.Anything, int64(7), 1, 20, int64(1)).Return(rows, int64(45), nil)
	c, w := newNoteHistoryTestContext("GET", "/api/note/histories?vault=main&path=a.md&page=1&pageSize=20", "", 1)

	f.handler.List(c)

	res := decodeRes(t, w)
	assert.Equal(t, float64(code.Success.Code()), res["code"])
	data := res["data"].(map[string]any)
	assert.Len(t, data["list"].([]any), 20)
	pager, ok := data["pager"].(map[string]any)
	assert.True(t, ok, "legacy response keeps its pager")
	assert.EqualValues(t, 45, pager["totalRows"], "legacy response keeps the total count")
	assert.NotContains(t, data, "hasMore")
	assert.NotContains(t, data, "nextCursor")
}
