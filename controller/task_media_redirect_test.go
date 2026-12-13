package controller

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	relaychannel "github.com/QuantumNous/new-api/relay/channel"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTaskMediaRedirectClientStripsProviderCredentialsWhenAllowed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	c.Request, _ = http.NewRequest(http.MethodGet, "http://127.0.0.1/video", nil)
	client := taskMediaRedirectClient(&http.Client{}, "", c, map[string]string{"Range": "bytes=0-1"}, false, false, true)
	require.NotNil(t, client.CheckRedirect)

	origin, err := http.NewRequest(http.MethodGet, "https://93.184.215.33/files/1", nil)
	require.NoError(t, err)
	redirect, err := http.NewRequest(http.MethodGet, "https://93.184.216.34/files/1?signature=test", nil)
	require.NoError(t, err)
	redirect.Header.Set("Authorization", "Bearer provider-secret")
	redirect.Header.Set("Range", "bytes=0-1")

	require.NoError(t, client.CheckRedirect(redirect, []*http.Request{origin}))
	assert.Empty(t, redirect.Header.Get("Authorization"))
	assert.Equal(t, "bytes=0-1", redirect.Header.Get("Range"))
}

func TestTaskMediaRedirectClientRejectsCredentialedCrossOriginByDefault(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(nil)
	c.Request, _ = http.NewRequest(http.MethodGet, "http://127.0.0.1/video", nil)
	client := taskMediaRedirectClient(&http.Client{}, "", c, nil, false, false, false)
	require.NotNil(t, client.CheckRedirect)

	origin, err := http.NewRequest(http.MethodGet, "https://93.184.215.33/files/1", nil)
	require.NoError(t, err)
	redirect, err := http.NewRequest(http.MethodGet, "https://93.184.216.34/files/1?signature=test", nil)
	require.NoError(t, err)
	redirect.Header.Set("Authorization", "Bearer provider-secret")

	err = client.CheckRedirect(redirect, []*http.Request{origin})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "credentialed cross-origin redirect")
	assert.Equal(t, "Bearer provider-secret", redirect.Header.Get("Authorization"))
}

func TestRedirectTaskMediaReturnsCDNLocationWithoutStreamingBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	task := setupGenericTaskTest(t)
	allowPrivateTaskMediaTest(t)

	var cdnHits atomic.Int32
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cdnHits.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("video-body"))
	}))
	defer cdn.Close()

	var upstreamAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamAuth = r.Header.Get("Authorization")
		w.Header().Set("Location", cdn.URL+"/video.mp4?signature=test")
		w.WriteHeader(http.StatusFound)
	}))
	defer upstream.Close()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "http://gateway.test/v1/tasks/"+task.TaskID+"/artifacts/video/direct", nil)
	err := redirectTaskMedia(c, task, &relaychannel.TaskContentRequest{
		URL:                 upstream.URL + "/v1/files/file.mp4",
		Method:              http.MethodGet,
		Headers:             map[string]string{"Authorization": "Bearer provider-secret"},
		CrossOriginRedirect: "strip",
	})

	require.NoError(t, err)
	assert.Equal(t, http.StatusFound, recorder.Code)
	assert.Equal(t, cdn.URL+"/video.mp4?signature=test", recorder.Header().Get("Location"))
	assert.Empty(t, recorder.Body.String())
	assert.Equal(t, "Bearer provider-secret", upstreamAuth)
	assert.Zero(t, cdnHits.Load(), "direct endpoint must not stream CDN bytes")
}

func TestRedirectTaskMediaReturnsCredentiallessURLWithoutFetching(t *testing.T) {
	gin.SetMode(gin.TestMode)
	task := setupGenericTaskTest(t)
	allowPrivateTaskMediaTest(t)

	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer cdn.Close()

	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodGet, "http://gateway.test/v1/tasks/"+task.TaskID+"/artifacts/video/direct", nil)
	err := redirectTaskMedia(c, task, &relaychannel.TaskContentRequest{
		URL:            cdn.URL + "/video.mp4?signature=test",
		Method:         http.MethodGet,
		Credentialless: true,
	})

	require.NoError(t, err)
	assert.Equal(t, http.StatusFound, recorder.Code)
	assert.Equal(t, cdn.URL+"/video.mp4?signature=test", recorder.Header().Get("Location"))
	assert.Empty(t, recorder.Body.String())
}
