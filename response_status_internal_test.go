package risego

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// v1.7.11 P2-05：缓冲写出对非法状态码兜底 500，避免 WriteHeader 越界 panic。
func TestWriteBufferedInvalidStatusFallback(t *testing.T) {
	rec := httptest.NewRecorder()
	r := &Response{status: 0, header: make(http.Header)}
	writeBuffered(rec, r, false, false)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("非法缓冲状态应兜底 500，实际 %d", rec.Code)
	}
}
