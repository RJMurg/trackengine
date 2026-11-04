FROM golang:1.27-alpine AS build

WORKDIR /usr/src/app

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /trackengine ./cmd/trackengine


FROM gcr.io/distroless/static-debian12:nonroot

COPY --from=build /trackengine /trackengine

EXPOSE 3555

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s \
    CMD ["/trackengine", "healthcheck"]

ENTRYPOINT ["/trackengine"]
