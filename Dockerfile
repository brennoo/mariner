# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.26.11-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w" -o /out/mariner ./cmd/mariner

FROM alpine:3.24

ARG HELM_VERSION=v3.17.1
ARG HELMFILE_VERSION=1.7.1
ARG HELM_DIFF_VERSION=v3.10.0
ARG HELM_SECRETS_VERSION=v4.6.2
ARG KUBECTL_VERSION=v1.32.2
ARG SOPS_VERSION=v3.9.4
ARG YQ_VERSION=v4.45.1
ARG TARGETARCH

RUN ARCH="${TARGETARCH:-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')}" && \
    apk add --no-cache ca-certificates curl git bash tar jq aws-cli && \
    curl -fsSL "https://get.helm.sh/helm-${HELM_VERSION}-linux-${ARCH}.tar.gz" | tar -xz -C /tmp && \
    mv "/tmp/linux-${ARCH}/helm" /usr/local/bin/helm && \
    rm -rf /tmp/linux-* && \
    curl -fsSL "https://github.com/helmfile/helmfile/releases/download/v${HELMFILE_VERSION}/helmfile_${HELMFILE_VERSION}_linux_${ARCH}.tar.gz" | tar -xz -C /usr/local/bin helmfile && \
    curl -fsSL "https://dl.k8s.io/release/${KUBECTL_VERSION}/bin/linux/${ARCH}/kubectl" -o /usr/local/bin/kubectl && \
    curl -fsSL "https://github.com/getsops/sops/releases/download/${SOPS_VERSION}/sops-${SOPS_VERSION}.linux.${ARCH}" -o /usr/local/bin/sops && \
    curl -fsSL "https://github.com/mikefarah/yq/releases/download/${YQ_VERSION}/yq_linux_${ARCH}" -o /usr/local/bin/yq && \
    chmod +x /usr/local/bin/helmfile /usr/local/bin/kubectl /usr/local/bin/sops /usr/local/bin/yq && \
    addgroup -g 1000 mariner && adduser -u 1000 -G mariner -D -h /home/mariner mariner && \
    mkdir -p /data /etc/mariner /home/mariner/.aws /home/mariner/.kube /home/mariner/.cache /home/mariner/.config /home/mariner/.local/share && \
    chown -R 1000:1000 /data /etc/mariner /home/mariner

ENV HOME=/home/mariner \
    XDG_DATA_HOME=/home/mariner/.local/share \
    XDG_CONFIG_HOME=/home/mariner/.config \
    XDG_CACHE_HOME=/home/mariner/.cache \
    HELM_PLUGINS=/home/mariner/.local/share/helm/plugins

USER 1000:1000
WORKDIR /home/mariner

RUN helm plugin install https://github.com/databus23/helm-diff --version "${HELM_DIFF_VERSION}" && \
    helm plugin install https://github.com/jkroepke/helm-secrets --version "${HELM_SECRETS_VERSION}" && \
    helm plugin list | grep -q diff && \
    helm plugin list | grep -q secrets

COPY --from=builder /out/mariner /usr/local/bin/mariner
COPY --chown=1000:1000 configs/example-mariner.yaml /etc/mariner/config.yaml

EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/mariner"]
CMD ["-config", "/etc/mariner/config.yaml"]
