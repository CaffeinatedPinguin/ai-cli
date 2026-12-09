FROM golang:1.24-bookworm AS build
WORKDIR /src
COPY go.mod *.go ./
COPY internal/ ./internal/
RUN go test ./... && \
    CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /out/chaos.exe . && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /out/chaos .

FROM scratch
COPY --from=build /out/ /
