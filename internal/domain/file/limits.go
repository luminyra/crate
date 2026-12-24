package file

// Limits are the most that one user or machine may upload to an app in a day,
// which starts at midnight UTC.
type Limits struct {
	Uploads int64
	Bytes   int64
}

// Usage is how much completed files hold.
type Usage struct {
	Files int64
	Bytes int64
}
