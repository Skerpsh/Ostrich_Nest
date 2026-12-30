# The nest as a small image: a static binary (no cgo: SQLite is pure Go)
# on distroless, running as a user without privileges.
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /ostrich-nest ./cmd/ostrich-nest

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /ostrich-nest /ostrich-nest
# The key, the index and the files: keep this volume.
VOLUME /data
ENV NEST_DATA=/data
EXPOSE 443 8080
ENTRYPOINT ["/ostrich-nest"]
CMD ["run"]
