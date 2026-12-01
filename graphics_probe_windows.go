//go:build windows

// The probe checks the OpenGL context before Fyne starts in a separate process.
package main

import (
	"errors"
	"fmt"
	"strings"

	"goclip/internal/mesalaunch"

	"github.com/go-gl/gl/v2.1/gl"
	"github.com/go-gl/glfw/v3.3/glfw"
)

func probeOpenGL(requireMesa bool) (int, error) {
	if err := glfw.Init(); err != nil {
		return mesalaunch.ProbeFailed, fmt.Errorf("initialize GLFW: %w", err)
	}
	defer glfw.Terminate()

	glfw.WindowHint(glfw.Visible, glfw.False)
	glfw.WindowHint(glfw.ContextVersionMajor, 2)
	glfw.WindowHint(glfw.ContextVersionMinor, 1)
	window, err := glfw.CreateWindow(16, 16, "goclip OpenGL probe", nil, nil)
	if err != nil {
		var glfwErr *glfw.Error
		if errors.As(err, &glfwErr) &&
			(glfwErr.Code == glfw.APIUnavailable || glfwErr.Code == glfw.VersionUnavailable) {
			return mesalaunch.ProbeUnsupported, err
		}
		return mesalaunch.ProbeFailed, err
	}
	if window == nil {
		return mesalaunch.ProbeFailed, errors.New("GLFW did not return a probe window")
	}
	defer window.Destroy()

	window.MakeContextCurrent()
	if err := gl.Init(); err != nil {
		return mesalaunch.ProbeFailed, fmt.Errorf("initialize OpenGL functions: %w", err)
	}
	renderer := gl.GetString(gl.RENDERER)
	if renderer == nil {
		return mesalaunch.ProbeFailed, errors.New("OpenGL did not report a renderer")
	}
	if requireMesa && !strings.Contains(strings.ToLower(gl.GoStr(renderer)), "llvmpipe") {
		return mesalaunch.ProbeFailed, errors.New("OpenGL did not select Mesa LLVMpipe")
	}
	return 0, nil
}
