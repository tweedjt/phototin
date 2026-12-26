// Runs one recognition model for PhotoTin. Numbers come in on stdin, and the answers go out on stdout.
// A value is: type (1 = float, 7 = int64), number of dimensions, the dimensions, then the numbers.
#include <onnxruntime/onnxruntime_c_api.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

enum { MAX = 32, MAX_NUMBERS = 1 << 26 };

static const OrtApi *ort;

static void stop(const char *reason) {
	fprintf(stderr, "%s\n", reason);
	exit(1);
}

static void check(OrtStatus *status) {
	if (status) stop(ort->GetErrorMessage(status));
}

// Returns 0 when there is nothing more to read.
static int take(void *into, size_t size, size_t count) {
	return fread(into, size, count, stdin) == count;
}

static void give(const void *from, size_t size, size_t count) {
	if (fwrite(from, size, count, stdout) != count) stop("cannot answer");
}

static size_t sizeOf(uint32_t type) {
	if (type == ONNX_TENSOR_ELEMENT_DATA_TYPE_FLOAT) return 4;
	if (type == ONNX_TENSOR_ELEMENT_DATA_TYPE_INT64) return 8;
	stop("unknown type");
	return 0;
}

static OrtValue *readValue(OrtMemoryInfo *memory, void **numbers) {
	uint32_t type, dimensions;
	int64_t shape[8], count = 1;
	if (!take(&type, 4, 1) || !take(&dimensions, 4, 1) || dimensions > 8 || !take(shape, 8, dimensions)) stop("bad input");
	for (uint32_t i = 0; i < dimensions; i++) {
		if (shape[i] < 1 || shape[i] > MAX_NUMBERS || (count *= shape[i]) > MAX_NUMBERS) stop("input too large");
	}
	size_t size = sizeOf(type);
	*numbers = malloc(count * size);
	if (!*numbers || !take(*numbers, size, count)) stop("bad input");
	OrtValue *value;
	check(ort->CreateTensorWithDataAsOrtValue(memory, *numbers, count * size, shape, dimensions, type, &value));
	return value;
}

static void writeValue(OrtValue *value) {
	OrtTensorTypeAndShapeInfo *info;
	ONNXTensorElementDataType type;
	size_t dimensions, count;
	int64_t shape[8];
	void *numbers;
	check(ort->GetTensorTypeAndShape(value, &info));
	check(ort->GetTensorElementType(info, &type));
	check(ort->GetDimensionsCount(info, &dimensions));
	if (dimensions > 8) stop("answer too complex");
	check(ort->GetDimensions(info, shape, dimensions));
	check(ort->GetTensorShapeElementCount(info, &count));
	check(ort->GetTensorMutableData(value, &numbers));
	uint32_t head[2] = {type, dimensions};
	give(head, 4, 2);
	give(shape, 8, dimensions);
	give(numbers, sizeOf(type), count);
	ort->ReleaseTensorTypeAndShapeInfo(info);
}

int main(int argc, char **argv) {
	if (argc != 3) stop("usage: phototin-model <model> <threads>");
	ort = OrtGetApiBase()->GetApi(ORT_API_VERSION);
	OrtEnv *env;
	OrtSessionOptions *options;
	OrtSession *session;
	OrtAllocator *allocator;
	OrtMemoryInfo *memory;
	check(ort->CreateEnv(ORT_LOGGING_LEVEL_ERROR, "phototin", &env));
	check(ort->CreateSessionOptions(&options));
	check(ort->SetIntraOpNumThreads(options, atoi(argv[2])));
	check(ort->CreateSession(env, argv[1], options, &session));
	check(ort->GetAllocatorWithDefaultOptions(&allocator));
	check(ort->CreateCpuMemoryInfo(OrtArenaAllocator, OrtMemTypeDefault, &memory));

	size_t inputs, outputs;
	char *inputNames[MAX], *outputNames[MAX];
	check(ort->SessionGetInputCount(session, &inputs));
	check(ort->SessionGetOutputCount(session, &outputs));
	if (inputs > MAX || outputs > MAX) stop("model too complex");
	for (size_t i = 0; i < inputs; i++) check(ort->SessionGetInputName(session, i, allocator, &inputNames[i]));
	for (size_t i = 0; i < outputs; i++) check(ort->SessionGetOutputName(session, i, allocator, &outputNames[i]));

	// Only the first input is asked for. The models PhotoTin uses have no others.
	for (uint32_t count; take(&count, 4, 1);) {
		if (count != 1) stop("one input at a time");
		void *numbers;
		OrtValue *input = readValue(memory, &numbers), *answers[MAX] = {0};
		check(ort->Run(session, NULL, (const char *const *)inputNames, (const OrtValue *const *)&input, 1,
			(const char *const *)outputNames, outputs, answers));
		uint32_t total = outputs;
		give(&total, 4, 1);
		for (size_t i = 0; i < outputs; i++) {
			writeValue(answers[i]);
			ort->ReleaseValue(answers[i]);
		}
		fflush(stdout);
		ort->ReleaseValue(input);
		free(numbers);
	}
	return 0;
}
