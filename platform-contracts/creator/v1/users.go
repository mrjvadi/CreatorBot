package creatorv1

import "time"

const (
	SubjAdminUsers      = "svc.v1.creator.admin.users"
	SubjAdminUser       = "svc.v1.creator.admin.user"
	SubjAdminUserCredit = "svc.v1.creator.admin.user.credit"
	SubjAdminUserPanel  = "svc.v1.creator.admin.user.panel"
)

type AdminUserRequest struct {
	Caller
	User string `json:"user"`
}

type AdminUserSummary struct {
	User          string    `json:"user"`
	FirstActivity time.Time `json:"first_activity"`
	LastActivity  time.Time `json:"last_activity"`
}

type AdminUserList struct {
	Items []AdminUserSummary `json:"items"`
	Total int                `json:"total"`
}

type AdminUserDetail struct {
	AdminUserSummary
	Instances InstanceList `json:"instances"`
}

type AdminUserCreditRequest struct {
	AdminUserRequest
	Operator  string `json:"operator"`
	Key       string `json:"key"`
	AmountTON string `json:"amount_ton"`
	Reason    string `json:"reason"`
}

type AdminUserCreditReply struct {
	CreditedAt time.Time `json:"credited_at"`
}

type AdminUserPanelRequest struct {
	Caller
	Operator string `json:"operator"`
	Session  string `json:"session"`
	Instance string `json:"instance"`
	// User and Reason are required when granting access. Both are empty when
	// resolving an existing grant for a proxied request.
	User   string `json:"user,omitempty"`
	Reason string `json:"reason,omitempty"`
}

type AdminUserPanelReply struct {
	User     string `json:"user"`
	AdminURL string `json:"admin_url"`
}

// UserStarted confirms that the creator bot registered a Telegram visitor.
type UserStarted struct {
	Registered bool `json:"registered"`
}
