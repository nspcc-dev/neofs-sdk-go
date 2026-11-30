package status

// All supported status codes.
const (
	OK                        = 0
	IncompleteSuccess         = 1
	InternalServerError       = 1024
	WrongNetMagic             = 1025
	SignatureVerificationFail = 1026
	NodeUnderMaintenance      = 1027
	BadRequest                = 1028
	Busy                      = 1029
	RequestExpired            = 1030
	ObjectAccessDenied        = 2048
	ObjectNotFound            = 2049
	ObjectLocked              = 2050
	LockIrregularObject       = 2051
	ObjectAlreadyRemoved      = 2052
	OutOfRange                = 2053
	QuotaExceeded             = 2054
	ContainerNotFound         = 3072
	EACLNotFound              = 3073
	ContainerLocked           = 3074
	ContainerAwaitTimeout     = 3075
	ContainerRevisionMismatch = 3076
	SessionTokenNotFound      = 4096
	SessionTokenExpired       = 4097
)

// All supported status details.
const (
	DetailIncompleteCause          = 0
	DetailCorrectNetMagic          = 0
	DetailObjectAccessDenialReason = 0
)
