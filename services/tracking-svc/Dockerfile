FROM golang:1.27.5-alpine AS build
ENV GOWORK=off
WORKDIR /src

COPY pkg/go.mod pkg/go.sum* ./pkg/
COPY services/tracking-svc/go.mod services/tracking-svc/go.sum* ./services/tracking-svc/
RUN cd services/tracking-svc && go mod download

COPY pkg/ ./pkg/
COPY services/tracking-svc/ ./services/tracking-svc/

RUN cd services/tracking-svc && CGO_ENABLED=0 go build -ldflags="-s -w" -o /out/tracking-svc ./cmd/tracking-svc

FROM gcr.io/distroless/static:nonroot
COPY --from=build /out/tracking-svc /usr/local/bin/tracking-svc
USER nonroot
EXPOSE 8083
ENTRYPOINT ["/usr/local/bin/tracking-svc"]
