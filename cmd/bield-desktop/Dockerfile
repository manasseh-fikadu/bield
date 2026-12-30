# Builds bield-desktop as one static file that runs on any Linux, with x264
# in it: `make desktop-agent` runs it. The toolchain stage is also what
# `make test-desktop` runs the tests in that need x264 or an X server.
FROM golang:1.27-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS toolchain
RUN apk add --no-cache bash build-base git nasm setxkbmap tigervnc xvfb
# The head of x264's stable branch.
ARG X264_COMMIT=b35605ace3ddf7c1a5d67a2eb553f034aef41d55
RUN git init -q /src/x264 && cd /src/x264 \
	&& git fetch -q --depth 1 https://code.videolan.org/videolan/x264.git "$X264_COMMIT" \
	&& git checkout -q FETCH_HEAD \
	&& ./configure --prefix=/opt/x264 --enable-static --enable-pic --disable-cli --disable-opencl --disable-interlaced \
		--bit-depth=8 --chroma-format=420 \
	&& make -j"$(nproc)" && make install \
	&& cp COPYING /opt/x264/COPYING \
	&& git archive --format=tar.gz --prefix=x264/ -o /opt/x264/x264-source.tar.gz HEAD
ENV PKG_CONFIG_PATH=/opt/x264/lib/pkgconfig CGO_ENABLED=1
WORKDIR /src/bield

FROM toolchain AS build
ARG VERSION=dev
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/bield-desktop ./cmd/bield-desktop
COPY internal/screen ./internal/screen
COPY LICENSE ./
RUN go build -tags x264 -trimpath -ldflags "-s -w -X main.version=$VERSION -linkmode external -extldflags -static" \
	-o /out/bield-desktop ./cmd/bield-desktop \
	&& cp LICENSE /out/LICENSE && cp /opt/x264/COPYING /out/LICENSE-x264 && cp /opt/x264/x264-source.tar.gz /out/

FROM scratch
COPY --from=build /out/ /
