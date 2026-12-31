FROM golang:1.26-alpine AS build
WORKDIR /src
COPY music-bot.zip .
RUN unzip -q music-bot.zip
WORKDIR /src/music-bot
RUN go mod tidy && CGO_ENABLED=0 go build -o /bot ./cmd/bot

FROM alpine:3.22
RUN apk add --no-cache ca-certificates ffmpeg
RUN ffmpeg -loglevel error -f lavfi -i "sine=frequency=440:duration=20" /test.mp3
COPY --from=build /bot /bot
CMD ["/bot"]
