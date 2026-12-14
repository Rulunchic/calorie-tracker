package main

import "C"

import (
	"net/http"
	"strings"
	"sync"
)

var (
	initStore sync.Once
	local     app
)

func main() {}

// RationRequest receives a path chosen by Tauri and opens one private store.
// The native caller releases the returned C string with free.
//
//export RationRequest
func RationRequest(database, method, path, body *C.char) *C.char {
	initStore.Do(func() {
		local.db, _ = openStore(C.GoString(database))
	})
	if local.db == nil {
		return C.CString(`{"error":"Не удалось открыть дневник на устройстве"}`)
	}
	req, err := http.NewRequest(C.GoString(method), "/api/"+C.GoString(path), strings.NewReader(C.GoString(body)))
	if err != nil {
		return C.CString(`{"error":"Некорректный запрос"}`)
	}
	_, data := local.response(req)
	return C.CString(string(data))
}
