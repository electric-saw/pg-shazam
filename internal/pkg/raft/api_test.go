package raft

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
)

func TestCoordinatorCancelQueryHandler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	api := NewCoordinatorAPI(nil)

	body := `{"process_id":42,"secret_key":7}`

	// Without a registered handler, any cancellation is answered 404 (so the
	// caller can fall back to the broadcast path).
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/queries/cancel", strings.NewReader(body))
	api.cancelQuery(c)
	assert.Equal(t, http.StatusNotFound, w.Code)

	// With a registered handler, cancellations succeed.
	api.SetCancelHandler(func(processID, secretKey uint32) bool { return true })
	w = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/queries/cancel", strings.NewReader(body))
	api.cancelQuery(c)
	assert.Equal(t, http.StatusOK, w.Code)
}
