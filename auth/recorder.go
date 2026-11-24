package auth

// Recorder receives authentication and authorization observations.
type Recorder interface {
	ObserveAuth(operation, outcome string)
	ObserveAuthorization(outcome string)
}

// NopRecorder discards observations.
type NopRecorder struct{}

// ObserveAuth discards an authentication observation.
func (NopRecorder) ObserveAuth(string, string) {}

// ObserveAuthorization discards an authorization observation.
func (NopRecorder) ObserveAuthorization(string) {}
