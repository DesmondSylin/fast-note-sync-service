package websocket_router

import "testing"

func TestSysPermissionMapping(t *testing.T) {
	for _, action := range []string{"SysProfileList", "SysUnitList", "SysUnitManifest", "SysHistoryList", "SysHistoryHash", "SysBlobDownload"} {
		if resolveRBACFunction(action) != "config_r" {
			t.Fatal(action)
		}
	}
	for _, action := range []string{"SysProfileCreate", "SysProfileRename", "SysProfileDelete", "SysUnitPrepare", "SysUnitCommit"} {
		if resolveRBACFunction(action) != "config_w" {
			t.Fatal(action)
		}
	}
}
