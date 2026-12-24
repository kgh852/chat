FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG TARGETARCH
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w -X main.version=$VERSION" -o /out/chat ./cmd/chat

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/chat /chat
ENV GOGC=50
USER 65532:65532
EXPOSE 2222 9090
ENTRYPOINT ["/chat"]
