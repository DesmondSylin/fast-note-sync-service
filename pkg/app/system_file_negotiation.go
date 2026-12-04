package app

// addSystemFileNegotiation leaves legacy authorization payloads untouched.
func addSystemFileNegotiation(data map[string]interface{}, protocolVersion int, maxSize int64) {
	if protocolVersion < 2 || maxSize <= 0 {
		return
	}
	data["systemFileSync"] = true
	data["systemFileUnitMaxSize"] = maxSize
}
