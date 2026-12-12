package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"plantpi/internal/camera"
)

// newCamera builds the camera the same way newRealSampler builds the I²C
// devices: a failure here is recorded and reported on the page, never fatal.
// The Pi can lose its ribbon cable without taking the dashboard down.
func newCamera(cfg Config) *camera.Camera {
	if !cfg.Camera {
		log.Printf("camera: disabled (-camera=false)")
		return camera.New(nil, nil, false, cfg.CameraLiveEvery, cfg.CameraInterval)
	}

	archive, err := camera.NewArchive(cfg.CameraDir, cfg.CameraKeep, cfg.CameraMaxAge)
	if err != nil {
		log.Printf("camera: %v", err)
		cam := camera.New(nil, nil, true, cfg.CameraLiveEvery, cfg.CameraInterval)
		cam.SetDeviceError(err.Error())
		return cam
	}

	var (
		device    camera.Device
		deviceErr string
	)
	if cfg.Demo {
		device = camera.NewFake()
	} else if dev, err := newCaptureDevice(cfg); err != nil {
		deviceErr = err.Error()
		log.Printf("camera: %v", err)
	} else {
		device = dev
		log.Printf("camera: capturing with %s into %s every %s",
			dev.Describe(), archive.Dir(), cfg.CameraInterval)
	}

	cam := camera.New(device, archive, true, cfg.CameraLiveEvery, cfg.CameraInterval)
	if deviceErr != "" {
		cam.SetDeviceError(deviceErr)
	}
	return cam
}

// newCaptureDevice picks a capture backend.
//
// "auto" prefers the Raspberry Pi camera stack and falls back to a USB webcam,
// so one binary serves both a Pi with a camera module and a board that has no
// CSI connector at all. The fallback is keyed on rpicam-apps being absent
// rather than on any guess about the board: that is the thing that actually
// decides whether the Pi path can work, and it is equally true of a Pi whose
// camera packages were never installed.
//
// Any other failure from the Pi backend is returned as-is. A rotation this
// package will not accept is a configuration mistake, and silently capturing
// from a webcam instead would hide it.
func newCaptureDevice(cfg Config) (camera.Device, error) {
	opts := camera.Options{
		Width:     cfg.CameraWidth,
		Height:    cfg.CameraHeight,
		Quality:   cfg.CameraQuality,
		Timeout:   cfg.CameraWarmup,
		Autofocus: cfg.CameraFocus,
		Rotation:  cfg.CameraRotation,
	}
	switch cfg.CameraBackend {
	case "rpicam":
		dev, err := camera.NewRPiCam(opts)
		if err != nil {
			return nil, err
		}
		return dev, nil
	case "usb":
		dev, err := camera.NewV4L2(cfg.CameraDevice, opts)
		if err != nil {
			return nil, err
		}
		return dev, nil
	}

	rpicam, err := camera.NewRPiCam(opts)
	if err == nil {
		return rpicam, nil
	}
	if !errors.Is(err, camera.ErrNoBinary) {
		return nil, err
	}
	usb, usbErr := camera.NewV4L2(cfg.CameraDevice, opts)
	if usbErr != nil {
		// Neither backend is installed. Report both, since which one the
		// user wants depends on hardware this process cannot see.
		return nil, fmt.Errorf("no capture backend available: %v; %v", err, usbErr)
	}
	return usb, nil
}

// logCameraDetection reports which module the firmware sees. It runs in the
// background because --list-cameras takes a moment, and its only job is to make
// an unplugged ribbon cable obvious in the log at startup rather than after the
// first capture interval.
func logCameraDetection(ctx context.Context, cfg Config) {
	if !cfg.Camera || cfg.Demo {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if model, err := camera.Detect(ctx, cfg.CameraBackend, cfg.CameraDevice); err != nil {
		log.Printf("camera: %v", err)
	} else {
		log.Printf("camera: detected %s", model)
	}
}

// growLightGate skips timelapse frames while the grow light is meant to be
// off. A frame taken in the dark is a black rectangle: it costs a capture, a
// few hundred KB of SD card and a slot in the archive, and it makes the
// finished timelapse flicker between lit and unlit.
//
// It reads the timer's desired state rather than the plug's actual one, so an
// unreachable plug cannot stall the timelapse indefinitely. A nil desired
// state means no schedule and no override are in force: plantpi has no opinion
// about the light, so it is in no position to call the room dark, and the
// frame is taken.
func growLightGate(timer *Timer) camera.Gate {
	return func() (bool, string) {
		desired := timer.Snapshot().Desired
		if desired == nil || *desired {
			return true, ""
		}
		return false, "grow light is off"
	}
}
