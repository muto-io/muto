// SPDX-License-Identifier: Apache-2.0
package tools

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// Limits restricts what the tools accept. The zero value only validates IDs.
type Limits struct {
	// Tenants that may be used; empty allows all.
	Tenants []string
	// Registries images may come from, as "<registry>[/<path>]"; empty allows
	// all. An entry matches whole path segments.
	Registries []string
	// TenantExists returns an error unless the Tenant exists; nil skips it.
	TenantExists func(ctx context.Context, tenantID string) error
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func checkID(argument, id string) error {
	if !dnsLabel.MatchString(id) {
		return fmt.Errorf("%s %q must be at most 63 lowercase letters, digits and hyphens", argument, id)
	}
	return nil
}

func (l Limits) checkTenant(id string) error {
	if err := checkID("tenant_id", id); err != nil {
		return err
	}
	if len(l.Tenants) > 0 && !slices.Contains(l.Tenants, id) {
		return fmt.Errorf("tenant %q is not allowed on this server", id)
	}
	return nil
}

func (l Limits) checkImage(image string) error {
	if len(l.Registries) == 0 {
		return nil
	}
	name := repository(image)
	for _, entry := range l.Registries {
		entry = strings.TrimSuffix(entry, "/")
		if name == entry || strings.HasPrefix(name, entry+"/") {
			return nil
		}
	}
	return fmt.Errorf("image %q is not from an allowed registry", image)
}

// repository returns image without tag and digest, with the registry that a
// short name implies: "busybox" is docker.io/library/busybox.
func repository(image string) string {
	name, _, _ := strings.Cut(image, "@")
	// A colon after the last slash starts a tag; before it, a registry port.
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		name = name[:i]
	}
	first, _, hasSlash := strings.Cut(name, "/")
	if !hasSlash {
		return "docker.io/library/" + name
	}
	if !strings.ContainsAny(first, ".:") && first != "localhost" {
		return "docker.io/" + name
	}
	return name
}
