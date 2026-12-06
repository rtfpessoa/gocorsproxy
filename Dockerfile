FROM --platform=$BUILDPLATFORM golang:1-alpine AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /app

COPY go.mod ./
RUN go mod download

COPY *.go ./
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o gocorsproxy

FROM gcr.io/distroless/static-debian12:nonroot

LABEL org.opencontainers.image.source=https://github.com/rtfpessoa/gocorsproxy
LABEL org.opencontainers.image.description="CORS proxy restricted to allowed origins and public destinations."

COPY --from=builder /app/gocorsproxy /gocorsproxy

EXPOSE 8111
USER nonroot:nonroot
ENTRYPOINT ["/gocorsproxy"]
