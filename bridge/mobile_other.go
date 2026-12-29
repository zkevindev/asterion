//go:build !darwin

package main

import "errors"

func runMobile(string, int, *backend) error { return errors.New("mobile adapters require macOS") }
func watchOwner(pid int)                    {}
