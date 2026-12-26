package main

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const modelIdleTime = 2 * time.Minute

// Tensor is what goes in and comes out of a model: numbers in a certain shape.
type Tensor struct {
	Shape   []int64
	Numbers []float32
	Tokens  []int64 // instead of Numbers, for text
}

// Model is a recognition model in a process of its own, which starts when needed and
// stops when nothing has used it for a while, so that its memory is only borrowed.
type Model struct {
	sync.Mutex
	name   string
	helper *exec.Cmd
	in     io.WriteCloser
	out    *bufio.Reader
	errors *bytes.Buffer
	idle   *time.Timer
}

func modelFile(name string) string {
	return filepath.Join(cmp.Or(os.Getenv("PHOTOTIN_MODELS"), "/usr/share/phototin/models"), name)
}

// hasModels is false outside the container, and where PHOTOTIN_RECOGNITION is off.
func hasModels() bool {
	if os.Getenv("PHOTOTIN_RECOGNITION") == "off" {
		return false
	}
	_, helperErr := exec.LookPath("phototin-model")
	_, modelErr := os.Stat(modelFile("clip-vision.onnx"))
	return helperErr == nil && modelErr == nil
}

func (m *Model) Run(input Tensor) ([]Tensor, error) {
	m.Lock()
	defer m.Unlock()
	if err := m.start(); err != nil {
		return nil, err
	}
	answers, err := m.ask(input)
	if err != nil {
		m.stop()
		return nil, fmt.Errorf("%s: %w %s", m.name, err, strings.TrimSpace(m.errors.String()))
	}
	return answers, nil
}

func (m *Model) start() (err error) {
	if m.helper != nil {
		m.idle.Reset(modelIdleTime)
		return nil
	}
	helper := exec.Command("nice", "-n", "10", "phototin-model", modelFile(m.name), "2")
	m.errors = &bytes.Buffer{}
	helper.Stderr = m.errors
	in, inErr := helper.StdinPipe()
	out, outErr := helper.StdoutPipe()
	if err := errors.Join(inErr, outErr); err != nil {
		return err
	}
	if err := helper.Start(); err != nil {
		return err
	}
	m.helper, m.in, m.out = helper, in, bufio.NewReaderSize(out, 1<<16)
	m.idle = time.AfterFunc(modelIdleTime, func() {
		m.Lock()
		defer m.Unlock()
		if m.helper == helper {
			m.stop()
		}
	})
	return nil
}

func (m *Model) stop() {
	m.idle.Stop()
	m.in.Close()
	m.helper.Process.Kill()
	m.helper.Wait()
	m.helper = nil
}

func (m *Model) ask(input Tensor) ([]Tensor, error) {
	kind, numbers := uint32(1), any(input.Numbers)
	if input.Tokens != nil {
		kind, numbers = 7, input.Tokens
	}
	var message bytes.Buffer
	for _, part := range []any{[]uint32{1, kind, uint32(len(input.Shape))}, input.Shape, numbers} {
		binary.Write(&message, binary.LittleEndian, part)
	}
	if _, err := m.in.Write(message.Bytes()); err != nil {
		return nil, err
	}
	var count uint32
	if err := binary.Read(m.out, binary.LittleEndian, &count); err != nil {
		return nil, err
	}
	answers := make([]Tensor, count)
	for i := range answers {
		if err := m.readAnswer(&answers[i]); err != nil {
			return nil, err
		}
	}
	return answers, nil
}

func (m *Model) readAnswer(answer *Tensor) error {
	var head [2]uint32
	if err := binary.Read(m.out, binary.LittleEndian, &head); err != nil {
		return err
	}
	answer.Shape = make([]int64, head[1])
	if err := binary.Read(m.out, binary.LittleEndian, answer.Shape); err != nil {
		return err
	}
	size := int64(1)
	for _, length := range answer.Shape {
		size *= length
	}
	if head[0] == 7 {
		answer.Tokens = make([]int64, size)
		return binary.Read(m.out, binary.LittleEndian, answer.Tokens)
	}
	answer.Numbers = make([]float32, size)
	return binary.Read(m.out, binary.LittleEndian, answer.Numbers)
}
