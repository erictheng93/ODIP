package ports

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
)

// Identity 是已驗證的呼叫者。租戶只來自驗證結果，不接受請求參數。
type Identity struct {
	Tenant uuid.UUID
	User   string
}

// ErrUnauthenticated 表示缺少、無效或過期的憑證。呼叫端一律回 401，不區分原因。
var ErrUnauthenticated = errors.New("unauthenticated")

// Authenticator 由請求取得身分。正式環境的 OIDC 實作待資安簽核後接上，
// 現階段只有本機開發用的靜態 token 轉接器（internal/adapters/devauth）。
type Authenticator interface {
	Authenticate(r *http.Request) (Identity, error)
}

// ErrAuthzUnavailable 表示授權服務無法回答。此時一律拒絕，不得由快取放行。
var ErrAuthzUnavailable = errors.New("authorization service unavailable")

// Authorizer 是 OpenFGA 的最小介面。user 為 "user:<id>"，object 為 "<type>:<id>"。
type Authorizer interface {
	Check(ctx context.Context, user, relation, object string) (bool, error)
	// ListObjects 回傳 user 對 objectType 具有 relation 的物件識別（不含型別前綴）。
	ListObjects(ctx context.Context, user, relation, objectType string) ([]string, error)
}
