package agentd

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The desktop webview could not deliver a multipart body through its custom URL
// scheme, so /stt rejected every recording. A raw audio body has no multipart
// framing to lose and must be accepted.
func TestReadSTTAudio_AcceptsRawAudioBody(t *testing.T) {
	t.Parallel()

	want := []byte("RIFFfake-wav-payload")
	req := httptest.NewRequest(http.MethodPost, "/stt", bytes.NewReader(want))
	req.Header.Set("Content-Type", "audio/wav")
	recorder := httptest.NewRecorder()

	got, ok := readSTTAudio(recorder, req)
	require.True(t, ok, "raw audio body must be accepted, got %d %s", recorder.Code, recorder.Body.String())
	require.Equal(t, want, got)
}

func TestReadSTTAudio_StillAcceptsMultipart(t *testing.T) {
	t.Parallel()

	want := []byte("RIFFmultipart-payload")
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("audio", "prompt.wav")
	require.NoError(t, err)
	_, err = part.Write(want)
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	req := httptest.NewRequest(http.MethodPost, "/stt", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	recorder := httptest.NewRecorder()

	got, ok := readSTTAudio(recorder, req)
	require.True(t, ok, "multipart must keep working for the browser build")
	require.Equal(t, want, got)
}

// An empty recording previously reached the transcription backend and surfaced
// as a confusing upstream error; reject it here with a clear reason instead.
func TestReadSTTAudio_RejectsEmptyBodies(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name        string
		contentType string
	}{
		{name: "raw", contentType: "audio/wav"},
		{name: "unset content type", contentType: ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodPost, "/stt", strings.NewReader(""))
			if test.contentType != "" {
				req.Header.Set("Content-Type", test.contentType)
			}
			recorder := httptest.NewRecorder()

			_, ok := readSTTAudio(recorder, req)
			require.False(t, ok)
			require.Equal(t, http.StatusBadRequest, recorder.Code)
			require.Contains(t, recorder.Body.String(), "empty audio")
		})
	}
}

func TestReadSTTAudio_RejectsMalformedMultipart(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodPost, "/stt", strings.NewReader("not-multipart"))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=nope")
	recorder := httptest.NewRecorder()

	_, ok := readSTTAudio(recorder, req)
	require.False(t, ok)
	require.Equal(t, http.StatusBadRequest, recorder.Code)
}

// The desktop webview drops binary request bodies, so audio arrives as base64
// inside an ordinary JSON body. This is the path the packaged app uses.
func TestReadSTTAudio_AcceptsBase64JSONBody(t *testing.T) {
	t.Parallel()

	want := []byte("RIFF\x00\x01binary\xff\xfepayload")
	body, err := json.Marshal(map[string]string{
		"audio":    base64.StdEncoding.EncodeToString(want),
		"mimeType": "audio/wav",
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/stt", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	got, ok := readSTTAudio(recorder, req)
	require.True(t, ok, "base64 JSON must be accepted, got %d %s", recorder.Code, recorder.Body.String())
	require.Equal(t, want, got, "binary payload must survive the base64 round trip")
}

func TestReadSTTAudio_AcceptsDataURLPrefixedAudio(t *testing.T) {
	t.Parallel()

	want := []byte("RIFFdata-url")
	body, err := json.Marshal(map[string]string{
		"audio": "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(want),
	})
	require.NoError(t, err)

	req := httptest.NewRequest(http.MethodPost, "/stt", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()

	got, ok := readSTTAudio(recorder, req)
	require.True(t, ok)
	require.Equal(t, want, got)
}

func TestReadSTTAudio_RejectsBadJSONAudio(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name string
		body string
		want string
	}{
		{name: "empty audio field", body: `{"audio":""}`, want: "empty audio"},
		{name: "not base64", body: `{"audio":"!!!not-base64!!!"}`, want: "bad audio encoding"},
		{name: "malformed json", body: `{"audio":`, want: "bad json body"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodPost, "/stt", strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()

			_, ok := readSTTAudio(recorder, req)
			require.False(t, ok)
			require.Equal(t, http.StatusBadRequest, recorder.Code)
			require.Contains(t, recorder.Body.String(), test.want)
		})
	}
}
