package dbmcp

import (
	"context"
	"errors"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/x/mongo/driver/topology"
)

var errSQLConnect = errors.New("acquiring a SQL connection")

// Driver messages can include SQL, field values, hostnames and credentials.
// Only application refusals and these fixed messages may cross the MCP boundary.
func publicError(ctx context.Context, err error) (code, message string) {
	var denied refusal
	if errors.As(err, &denied) {
		return "refused", denied.Error()
	}
	const canceled = "The database operation was canceled."
	const timeout = "The database operation timed out or was interrupted."
	const invalid = "The database rejected the query. Check field types and grouping."
	const permission = "The configured database reader lacks permission for this operation."
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return "canceled", canceled
	}
	const busy = "The database reader is at capacity. Retry later."
	if errors.Is(err, errBusy) {
		return "busy", busy
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		if strings.HasPrefix(pg.Code, "22") { // Data exception.
			return "invalid_query", invalid
		}
		switch pg.Code {
		case "53300":
			return "busy", busy
		case "42501":
			return "denied", permission
		case "42601", "42702", "42703", "42803", "42804", "42883", "42P10", "42P18":
			return "invalid_query", invalid
		case "57014": // Includes a server-side statement timeout.
			return "timeout", timeout
		}
	}
	var my *mysql.MySQLError
	if errors.As(err, &my) {
		switch my.Number {
		case 1040, 1203:
			return "busy", busy
		case 1226:
			if strings.Contains(my.Message, "'max_user_connections'") || strings.Contains(my.Message, "'max_connections_per_hour'") {
				return "busy", busy
			}
		case 1044, 1142, 1143:
			return "denied", permission
		case 1052, 1054, 1055, 1064, 1111, 1140, 1264, 1292, 1366, 1690:
			return "invalid_query", invalid
		case 1205, 1317, 3024: // Lock wait, interrupted statement, execution deadline.
			return "timeout", timeout
		}
	}
	var mg mongo.ServerError
	if errors.As(err, &mg) {
		if mg.HasErrorCode(50) {
			return "timeout", timeout
		}
		if mg.HasErrorCode(13) {
			return "denied", permission
		}
		if mg.HasErrorCode(2) || mg.HasErrorCode(9) || mg.HasErrorCode(14) {
			return "invalid_query", invalid
		}
	}
	const unavailable = "The database operation could not complete."
	// These phases precede a usable connection. Selection and checkout can
	// wrap DeadlineExceeded even though no server has received the query.
	if errors.Is(err, errSQLConnect) || errors.As(err, &topology.ServerSelectionError{}) ||
		errors.As(err, &topology.WaitQueueTimeoutError{}) {
		return "unavailable", unavailable
	}
	if mongo.IsTimeout(err) { // Also recognizes wrapped context and network deadlines.
		return "timeout", timeout
	}
	return "unavailable", unavailable
}
