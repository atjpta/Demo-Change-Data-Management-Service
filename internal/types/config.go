package types

type UploadConfig struct {
	Dir     string
	MaxRows int
}

type VietfulConfig struct {
	BaseURL      string
	AuthURL      string
	Realm        string
	ClientID     string
	ClientSecret string
}
