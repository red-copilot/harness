// Package console composes the v6 platform API, the legacy Run API, the static
// operator UI and unauthenticated operational endpoints behind one HTTP
// handler. It owns routing, request metrics and browser security headers only;
// each API handler remains responsible for its own authentication and method
// contract.
package console
