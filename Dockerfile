# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/refresh ./cmd/refresh
RUN CGO_ENABLED=0 go build -o /out/refresh ./cmd/refresh

FROM nginxinc/nginx-unprivileged:1.27-alpine

ARG VERSION=dev
ARG CREATED=unknown
ARG REVISION=unknown

USER root
RUN apk add --no-cache curl \
  && curl -fsSL https://cdn.jsdelivr.net/npm/docsify@4/lib/docsify.min.js -o /tmp/docsify.min.js \
  && curl -fsSL https://cdn.jsdelivr.net/npm/docsify@4/lib/themes/vue.css -o /tmp/docsify-theme.css \
  && curl -fsSL https://cdn.jsdelivr.net/npm/docsify@4/lib/plugins/front-matter.min.js -o /tmp/docsify-front-matter.min.js \
  && curl -fsSL https://cdn.jsdelivr.net/npm/prismjs@1/components/prism-bash.min.js -o /tmp/prism-bash.min.js \
  && curl -fsSL https://cdn.jsdelivr.net/npm/prismjs@1/components/prism-hcl.min.js -o /tmp/prism-hcl.min.js \
  && curl -fsSL https://cdn.jsdelivr.net/npm/prismjs@1/components/prism-json.min.js -o /tmp/prism-json.min.js \
  && curl -fsSL https://cdn.jsdelivr.net/npm/docsify-copy-code@2/dist/docsify-copy-code.min.js -o /tmp/docsify-copy-code.min.js \
  # Drop Google Fonts @import so CSP can stay script/style 'self' only;
  # the theme already falls back to Helvetica/Arial/monospace stacks.
  && sed -i 's/@import url("https:\/\/fonts.googleapis.com\/[^"]*");//' /tmp/docsify-theme.css

COPY --from=build /out/refresh /usr/local/bin/refresh
COPY site/ /usr/share/nginx/html/
# Baked in as the live config: the root filesystem is read-only at runtime, so the entrypoint cannot copy it in.
COPY nginx.conf.template /etc/nginx/conf.d/default.conf
COPY docker-entrypoint.sh /docker-entrypoint.sh

ENV IMAGE_VERSION=${VERSION} \
    CREATED=${CREATED} \
    REVISION=${REVISION}

# providers.yaml is mounted at deploy time (Helm ConfigMap); no baked-in list.
RUN mkdir -p /usr/share/nginx/html/vendor /etc/slim-opentofu-registry \
  && mv /tmp/docsify.min.js /tmp/docsify-front-matter.min.js /usr/share/nginx/html/vendor/ \
  && mv /tmp/docsify-theme.css /usr/share/nginx/html/vendor/docsify-theme.css \
  && mv /tmp/prism-bash.min.js /tmp/prism-hcl.min.js /tmp/prism-json.min.js /tmp/docsify-copy-code.min.js /usr/share/nginx/html/vendor/ \
  && printf '{"chart":"%s","version":"%s","created":"%s","revision":"%s"}\n' \
       "$VERSION" "$VERSION" "$CREATED" "$REVISION" \
       > /usr/share/nginx/html/version.json \
  && chmod +x /docker-entrypoint.sh /usr/local/bin/refresh \
  && chown -R 101:101 /usr/share/nginx/html /etc/slim-opentofu-registry

USER 101
ENTRYPOINT ["/docker-entrypoint.sh"]
