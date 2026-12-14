# A Linux environment for building and testing Flint from any host (see
# docs/DEVELOPMENT.md, "Building on Linux"): Go, the X11, Wayland and EGL
# headers Gio links against (the packages of Gio's own CI, .builds/linux.yml
# in gioui.org), Task for Taskfile.yml, and Xvfb with xwd/ImageMagick to run
# the window headless and screenshot it.
#
#   docker build -t flint-linux build/linux
#   docker run --rm -v "$PWD:/src" -w /src flint-linux go test ./...
#
# The base image is pinned by digest and Task by version; Dependabot doesn't
# track them, so bump them together with go.mod and the CI's TASK_VERSION.
FROM golang:1.27.3-trixie@sha256:c65ecfe613b539ac74c62a4c3b2c27e8f8a6076384c8f27e8a3c0f3be17cc385

RUN apt-get update \
	&& apt-get install -y --no-install-recommends \
		build-essential pkg-config \
		libwayland-dev libx11-dev libx11-xcb-dev libxkbcommon-dev libxkbcommon-x11-dev \
		libegl1-mesa-dev libgles2-mesa-dev libffi-dev libxcursor-dev libxfixes-dev libvulkan-dev \
		xvfb x11-apps imagemagick dbus-x11 \
		ripgrep \
	&& rm -rf /var/lib/apt/lists/*

ENV GOPROXY=https://proxy.golang.org,direct \
	CGO_ENABLED=1 \
	GOFLAGS=-buildvcs=false

RUN go install github.com/go-task/task/v3/cmd/task@v3.40.1 && rm -rf /root/.cache/go-build /go/pkg/mod
