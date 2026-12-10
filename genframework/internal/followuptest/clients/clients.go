// Package clients mirrors the provider-side clients contract for the fixture.
package clients

import "github.com/terraprovider/tf-msadmin/genframework/internal/followuptest/svc"

type Client struct {
	Svc *svc.Service
}
