FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY . .
RUN go mod tidy && CGO_ENABLED=0 go build -o /bot ./cmd/bot

FROM alpine:3.23
RUN apk add --no-cache ca-certificates ffmpeg python3 py3-pip nodejs
RUN pip install --break-system-packages --no-cache-dir "yt-dlp[default]"
COPY --from=build /bot /bot
COPY --from=build /src/worker.py /worker.py
CMD ["/bot"]
