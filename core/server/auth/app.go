package auth

import "context"

// The apps people sign in to. A session, and every access token made from it,
// is good only at the app it was made in.
const (
	AppWebmail = "webmail"
	AppAdmin   = "admin"
)

type appKey struct{}

// WithApp marks ctx's request as one to app.
func WithApp(ctx context.Context, app string) context.Context {
	return context.WithValue(ctx, appKey{}, app)
}

// AppFrom is the app ctx's request is to, "" in a process that serves both,
// where a session is good at either.
func AppFrom(ctx context.Context) string {
	app, _ := ctx.Value(appKey{}).(string)
	return app
}

// goodAt reports whether what was made in app may be used by ctx's request.
func goodAt(ctx context.Context, app string) bool {
	here := AppFrom(ctx)
	return here == "" || here == app
}
