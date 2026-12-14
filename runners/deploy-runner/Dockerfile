FROM node:22-bookworm-slim AS node

FROM debian:bookworm-slim

RUN sed -i -e 's|http://deb.debian.org|http://mirrors.aliyun.com|g' -e 's|http://security.debian.org|http://mirrors.aliyun.com|g' /etc/apt/sources.list.d/debian.sources \
    && apt-get update \
    && apt-get install -y --no-install-recommends \
        git ca-certificates openssh-client tini libstdc++6 \
        php-cli php-mbstring php-xml php-curl composer \
        python3 python3-pip python3-venv \
    && rm -rf /var/lib/apt/lists/*

COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules /usr/local/lib/node_modules
RUN ln -sf /usr/local/lib/node_modules/npm/bin/npm-cli.js /usr/local/bin/npm \
    && ln -sf /usr/local/lib/node_modules/npm/bin/npx-cli.js /usr/local/bin/npx \
    && npm install -g pnpm@10
ENV PIP_INDEX_URL=https://mirrors.aliyun.com/pypi/simple/
RUN pip3 install --break-system-packages uv

COPY common/entrypoint.sh /usr/local/bin/runner-entrypoint
COPY deploy-runner/deploy.sh /usr/local/bin/deploy.sh
RUN chmod +x /usr/local/bin/runner-entrypoint /usr/local/bin/deploy.sh

ENTRYPOINT ["/usr/local/bin/runner-entrypoint"]
CMD ["sleep", "infinity"]
