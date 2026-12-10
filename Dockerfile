FROM golang:1.27.4-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/angelware ./cmd/angelware \
    && cp /usr/local/go/LICENSE /out/Go-LICENSE.txt

FROM scratch
COPY --from=build /out/angelware /angelware
COPY --from=build /out/Go-LICENSE.txt /licenses/Go-LICENSE.txt
COPY LICENSE THIRD_PARTY_NOTICES.md /licenses/
USER 65534:65534
EXPOSE 3074/tcp 3074/udp 3075/udp 3658/udp
ENTRYPOINT ["/angelware"]
