package backend

import (
	"errors"

	mssql "github.com/microsoft/go-mssqldb"
)

// mssqlTransientNumbers are the SQL Server / Azure SQL error numbers Microsoft
// lists as transient (connection establishment, failover/throttling, and
// statement-level contention). A decided=true verdict keeps the caller's neutral
// socket/EOF rules from voting on an error the server actually answered — a
// server that replied has a working connection, exactly as on the other engines.
var mssqlTransientNumbers = map[int32]bool{
	// Connection / transport
	64: true, 233: true, 4060: true, 4221: true, 10053: true, 10054: true,
	10928: true, 10929: true,
	// Azure SQL failover / throttling
	40020: true, 40143: true, 40166: true, 40197: true, 40501: true,
	40540: true, 40613: true, 42108: true, 42109: true,
	49918: true, 49919: true, 49920: true,
	// Statement-level contention
	1205: true, // deadlock victim
	1222: true, // lock request timeout
}

// TransientError is the SQL Server half of the retry decision. An error the
// driver typed as mssql.Error is decided by its number table; anything else
// returns (false, false) and leaves the caller's neutral rules in charge.
func (sqlserverBackend) TransientError(err error) (bool, bool) {
	var me mssql.Error
	if errors.As(err, &me) {
		return mssqlTransientNumbers[me.Number], true
	}
	return false, false
}
