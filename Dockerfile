# Recognition models. All may be used commercially: see models/README.md.
FROM scratch AS models
ARG CLIP=https://huggingface.co/Xenova/clip-vit-base-patch32/resolve/6b7c523703ae26e39be4b03774966f8571c7f523
ADD --chmod=644 --checksum=sha256:583fd1110a514667812fee7d684952aaf82a99b959760c8d7dca7e0ab9839299 $CLIP/onnx/vision_model_quantized.onnx /clip-vision.onnx
ADD --chmod=644 --checksum=sha256:73baab855d406190da9faa498cfedf65f15cf309f4cc7385b7b032e6d08e5c3a $CLIP/onnx/text_model_quantized.onnx /clip-text.onnx
ADD --chmod=644 --checksum=sha256:5047b556ce86ccaf6aa22b3ffccfc52d391ea4accdab9c2f2407da5b742d4363 $CLIP/vocab.json /vocab.json
ADD --chmod=644 --checksum=sha256:9fd691f7c8039210e0fced15865466c65820d09b63988b0174bfe25de299051a $CLIP/merges.txt /merges.txt
ADD --chmod=644 --checksum=sha256:8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4 https://huggingface.co/opencv/face_detection_yunet/resolve/3cc26e7f1014a5ee5d74a42acee58bafc9d0a310/face_detection_yunet_2023mar.onnx /face-finder.onnx
ADD --chmod=644 --checksum=sha256:0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79 https://huggingface.co/opencv/face_recognition_sface/resolve/3d7082438a6e4551e840c9b2bb60b71e8da4b524/face_recognition_sface_2021dec.onnx /face-reader.onnx
ADD --chmod=644 --checksum=sha256:a431985659dc921974177a95adcfbb90fd9e51989a5e04d70d0b75f597b6e61d https://huggingface.co/PaddlePaddle/PP-OCRv5_mobile_det_onnx/resolve/e6f4fa85f00e168c862bc462aebca69eef9b3d3d/inference.onnx /text-finder.onnx
ADD --chmod=644 --checksum=sha256:7888113072263cb471b93f66dd5e2ad70548dc526fa1ace760d0d973dd121498 https://huggingface.co/PaddlePaddle/latin_PP-OCRv5_mobile_rec_onnx/resolve/89d3a50e2c27e2e7cceeab0e944c25c807d5db4f/inference.onnx /text-reader.onnx
COPY server/models/letters.txt /letters.txt

FROM alpine:3.23 AS model-helper
RUN apk add --no-cache gcc musl-dev onnxruntime-dev
COPY server/models/run.c .
RUN gcc -O2 -Wall -Werror -o /phototin-model run.c -lonnxruntime

FROM alpine:3.23 AS runtime
RUN apk add --no-cache exiftool ffmpeg onnxruntime tzdata vips-tools vips-heif
COPY --from=models / /usr/share/phototin/models/
COPY --from=model-helper /phototin-model /usr/local/bin/

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS source
WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY server .
ENV CGO_ENABLED=0

FROM source AS build
ARG TARGETOS TARGETARCH VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    GOOS=$TARGETOS GOARCH=$TARGETARCH go build -tags server -trimpath -ldflags="-s -w -X main.version=$VERSION" -o /phototin .

FROM golang:1.27-alpine AS test-tools
RUN apk add --no-cache exiftool ffmpeg onnxruntime vips-tools vips-heif
COPY --from=models / /usr/share/phototin/models/
COPY --from=model-helper /phototin-model /usr/local/bin/

FROM test-tools AS test
ARG RUNS=1 TAGS=server
WORKDIR /src
COPY --from=source /src .
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go vet -tags "$TAGS" ./... && CGO_ENABLED=0 go test -tags "$TAGS" -v -count=${RUNS:-1} ./...

FROM runtime
LABEL org.opencontainers.image.title="PhotoTin" org.opencontainers.image.licenses="AGPL-3.0-only"
COPY --from=build /phototin /usr/local/bin/phototin
RUN install -d -o 1000 -g 1000 /data /photos
USER 1000:1000
VOLUME /data /photos
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
CMD ["phototin"]
