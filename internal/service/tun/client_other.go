//go:build !linux

package tun

import (
	"context"

	"github.com/nelvko/lazyclash/internal/mihomo"
)

func runApproval(context.Context, string) error                           { return unavailable }
func (Change) Begin(context.Context, string) (Permission, error)          { return nil, unavailable }
func (Approval) Check(int) error                                          { return unavailable }
func Current() (Owner, error)                                             { return Owner{}, unavailable }
func CheckDevice() error                                                  { return unavailable }
func CheckLaunch() error                                                  { return unavailable }
func VerifyProcess(int, int, bool) error                                  { return unavailable }
func (*Client) Check(context.Context) error                               { return unavailable }
func (*Client) Lock(context.Context, int, string, mihomo.TUNConfig) error { return unavailable }
func (*Client) Unlock()                                                   {}
func (*Client) Prepare(context.Context) error                             { return unavailable }
func (*Client) Commit(context.Context, int, mihomo.TUNConfig) error       { return unavailable }
func (*Client) Active(context.Context, int) (bool, error)                 { return false, unavailable }
func (*Client) Withdraw(context.Context) error                            { return unavailable }
func (*Client) Release(context.Context) error                             { return unavailable }
func (*Client) Cleanup(context.Context, string) error                     { return nil }
func PendingApproval(int) (bool, error)                                   { return false, unavailable }
func (Change) RecoverStaging(context.Context) error                       { return unavailable }
func (Change) Published(int) (bool, error)                                { return false, unavailable }
