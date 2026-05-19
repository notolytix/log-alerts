package types

type LogEntry struct {
	Msg     string `json:"_msg"`
	Host    string `json:"host"`
	Level   string `json:"level"`
	Service string `json:"service"`
}
