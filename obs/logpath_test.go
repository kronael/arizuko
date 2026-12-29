package obs

import "testing"

func TestLogPathHidesTheTokenOfEveryBearerRoute(t *testing.T) {
	for path, want := range map[string]string{
		"/chat/s3cret":           "/chat/{token}",
		"/chat/s3cret/":          "/chat/{token}/",
		"//chat/s3cret/turn/sse": "//chat/{token}/turn/sse",
		"/hook/s3cret":           "/hook/{token}",
		"/slink/s3cret/config":   "/slink/{token}/config",
		"/pair/s3cret":           "/pair/{token}",
		"/invite/s3cret":         "/invite/{token}",
		"/chat/stream":           "/chat/stream",
		"/chat/":                 "/chat/",
		"/me/chats/atlas/t1/sse": "/me/chats/atlas/t1/sse",
		"/pub/chat/page.html":    "/pub/chat/page.html",
		"/":                      "/",
		"":                       "",
	} {
		if got := LogPath(path); got != want {
			t.Errorf("LogPath(%q) = %q, want %q", path, got, want)
		}
	}
}
