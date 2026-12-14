FROM golang:1.26-bookworm

RUN sed -i -e 's|http://deb.debian.org|http://mirrors.aliyun.com|g' -e 's|http://security.debian.org|http://mirrors.aliyun.com|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends git ca-certificates openssh-client tini \
    && rm -rf /var/lib/apt/lists/*

ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}
RUN GOBIN=/usr/local/bin go install github.com/google/ko@v0.19.1

COPY common/entrypoint.sh /usr/local/bin/runner-entrypoint
COPY go-builder/build.sh /usr/local/bin/build.sh
RUN chmod +x /usr/local/bin/runner-entrypoint /usr/local/bin/build.sh

ENV GOCACHE=/root/.cache/go-build
ENV GOMODCACHE=/go/pkg/mod
ENV CGO_ENABLED=0

ENTRYPOINT ["/usr/local/bin/runner-entrypoint"]
CMD ["sleep", "infinity"]
