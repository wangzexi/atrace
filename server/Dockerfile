# The server image is assembled from the binary and the web build that CI has already tested.
# Build from the repository root:  docker build -f server/Dockerfile .
FROM gcr.io/distroless/static-debian12
COPY --chmod=755 server/build/atrace-server /app/atrace-server
COPY client/web/build /app/web
WORKDIR /data
EXPOSE 8187
ENTRYPOINT ["/app/atrace-server"]
CMD ["serve", "--db", "/data/tokens.sqlite", "--core-dir", "/data/core", "--web-dir", "/app/web", "--addr", "0.0.0.0:8187"]
