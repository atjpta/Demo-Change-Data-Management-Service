FROM golang:1.26-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /app ./cmd/server \
 && CGO_ENABLED=0 go build -ldflags="-s -w" -o /migrate ./cmd/migrate \
 && mkdir -p /out/data/uploads

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /app /app
COPY --from=build /migrate /migrate
COPY --from=build --chown=65532:65532 /out/data /data
ENV UPLOAD_DIR=/data/uploads
EXPOSE 8080
ENTRYPOINT ["/app"]
