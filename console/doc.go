// Package console composes the v6 platform API, the legacy Run API and the
// static operator UI behind one HTTP handler. It owns routing and browser
// security headers only; each API handler remains responsible for its own
// authentication and method contract.
package console
