# Recognition models

They run inside the container. Photos never leave the server, and nothing is downloaded while PhotoTin runs.

| For | Model | License |
|---|---|---|
| Search in pictures | [CLIP ViT-B/32](https://github.com/openai/CLIP) by OpenAI, [converted](https://huggingface.co/Xenova/clip-vit-base-patch32) | MIT |
| Finding faces | [YuNet](https://github.com/opencv/opencv_zoo/tree/main/models/face_detection_yunet) by Shiqi Yu | MIT |
| Telling people apart | [SFace](https://github.com/opencv/opencv_zoo/tree/main/models/face_recognition_sface) | Apache 2.0 |
| Reading text | [PP-OCRv5 mobile](https://github.com/PaddlePaddle/PaddleOCR) by PaddlePaddle, for Latin letters. `letters.txt` comes with it | Apache 2.0 |

`run.c` runs a model in a process of its own, using [ONNX Runtime](https://onnxruntime.ai) (MIT).
