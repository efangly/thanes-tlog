package domain

import (
	"encoding/json"
	"time"
)

// Device is a registered mCOLD logger. Devices must be registered by an admin
// (bound to a tenant and department) before their MQTT traffic is accepted.
type Device struct {
	SN           string
	TenantID     string
	DepartmentID string
	Name         string
	Location     string
	FwVer        string
	Online       bool
	LastOnlineAt *time.Time
	LastSeenAt   *time.Time
	LastStatus   json.RawMessage // latest `status` payload
	Settings     json.RawMessage // latest `settings` payload
	ServerRev    int             // last config rev applied (reported by device)
	CreatedAt    time.Time
}

// Principal is the authenticated caller, derived from the bearer token.
type Principal struct {
	Subject       string
	TenantID      string
	DepartmentIDs []string
	Role          string // RoleAdmin when the token role maps to an admin role
	RawRole       string // role as issued by the auth server
}

const RoleAdmin = "admin"

func (p Principal) IsAdmin() bool { return p.Role == RoleAdmin }

// IsSuper is the platform operator, who publishes the firmware every tenant shares.
func (p Principal) IsSuper() bool { return p.IsAdmin() && p.RawRole == "SUPER" }

// Scope limits which devices a caller can see: the whole tenant (All) or only
// the listed departments. A non-All scope with no departments sees nothing.
type Scope struct {
	TenantID    string
	All         bool
	Departments []string
}

// ScopeOf returns the data scope for a principal: admins see their whole
// tenant, everyone else only their departments.
func ScopeOf(p Principal) Scope {
	return Scope{TenantID: p.TenantID, All: p.IsAdmin(), Departments: p.DepartmentIDs}
}

// AllowsDept reports whether a (tenant, department) pair is inside the scope.
func (s Scope) AllowsDept(tenant, dept string) bool {
	if tenant != s.TenantID {
		return false
	}
	if s.All {
		return true
	}
	for _, d := range s.Departments {
		if d == dept {
			return true
		}
	}
	return false
}

// Allows reports whether the device is inside the scope.
func (s Scope) Allows(d *Device) bool {
	return d != nil && s.AllowsDept(d.TenantID, d.DepartmentID)
}

// Status is the subset of the `status` payload the backend interprets.
// The full payload is kept raw in Device.LastStatus.
type Status struct {
	Raw        json.RawMessage
	UTC        *int64
	TempOK     bool
	TempC      *float64
	TripActive bool
	FwVer      string
}
