//go:build !linux

package httpapi

import "errors"

const projectCheckoutSupported = false

func publishProjectCheckout(stage, dest string) error { return errors.ErrUnsupported }
