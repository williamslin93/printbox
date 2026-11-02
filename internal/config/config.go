// Package config 负责加载 PrintBox 的运行时配置。
// 字段命名尽量对齐原程序 config.yml，便于无缝迁移。
package config

import (
	"os"
	"strconv"

	"gopkg.in/yaml.v3"
)

// Version 由构建时通过 -ldflags "-X printbox/internal/config.Version=x.y.z" 注入，
// 默认 "dev" 表示本地开发构建。
var Version = "dev"

type Config struct {
	Server  ServerConfig  `yaml:"server"`
	Printer PrinterConfig `yaml:"printer"`
	Device  DeviceConfig  `yaml:"device"`
	Store   StoreConfig   `yaml:"store"`
	Upload  UploadConfig  `yaml:"upload"`
}

type ServerConfig struct {
	Host      string `yaml:"host"`
	Port      int    `yaml:"port"`
	Token     string `yaml:"token"`     // 云端回调鉴权（可选）
	PublicURL string `yaml:"publicUrl"` // 对外访问地址（外网域名），用于生成自助打印二维码
}

type PrinterConfig struct {
	// Engine: file(调试输出到目录) | raw(TCP 9100) | cups(宿主 CUPS/lp)
	Engine    string `yaml:"engine"`
	Name      string `yaml:"name"`
	RawHost   string `yaml:"rawHost"`
	RawPort   int    `yaml:"rawPort"`
	IPPQueue  string `yaml:"ippQueue"` // IPP 打印队列路径，如 /ipp/print
	PaperSize string `yaml:"paperSize"` // A4 / A5 / 80mm 等
	Duplex    bool   `yaml:"duplex"`
	Copies    int    `yaml:"copies"`
	NUp       int    `yaml:"nup"`
	Grayscale bool   `yaml:"grayscale"`
	Landscape bool   `yaml:"landscape"`

	// Office 转换相关（可选）
	SofficePath string `yaml:"sofficePath"` // LibreOffice 可执行路径，空=自动探测
	MaxConvert  int    `yaml:"maxConvert"`  // 最大并发转换数，<=0 默认 2
}

type DeviceConfig struct {
	ID    string `yaml:"id"`
	Model string `yaml:"model"`
}

type StoreConfig struct {
	Path string `yaml:"path"` // sqlite 文件路径
}

type UploadConfig struct {
	Dir     string `yaml:"dir"`     // 上传文件保存目录
	CodeTTL int    `yaml:"codeTtl"` // 取件码有效期（分钟）
}

// Default 返回一套可开箱即用的默认配置。
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Host:  "0.0.0.0",
			Port:  10081, // 服务监听端口
			Token: "",
		},
		Printer: PrinterConfig{
			Engine:    "auto", // 自动发现局域网 IPP 打印机
			Name:      "PrintBox",
			RawHost:   "192.168.1.100",
			RawPort:   9100,
			PaperSize: "A4",
			Duplex:    false,
			Copies:    1,
			NUp:       1,
			Grayscale: false,
			Landscape: false,
		},
		Device: DeviceConfig{
			ID:    "printbox-001",
			Model: "ARM",
		},
		Store: StoreConfig{
			Path: "/data/printbox.db",
		},
		Upload: UploadConfig{
			Dir:     "/data/uploads",
			CodeTTL: 1440,
		},
	}
}

// Load 从 YAML 文件加载配置；文件不存在时返回默认值。
// 支持环境变量覆盖（便于容器内配置）：OP_SERVER_PORT / OP_PRINTER_ENGINE / OP_DEVICE_ID。
func Load(path string) (*Config, error) {
	cfg := Default()

	if path != "" {
		data, err := os.ReadFile(path)
		if err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}

	applyEnv(cfg)
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("OP_SERVER_PORT"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Server.Port = n
		}
	}
	if v := os.Getenv("OP_SERVER_TOKEN"); v != "" {
		cfg.Server.Token = v
	}
	if v := os.Getenv("OP_PUBLIC_URL"); v != "" {
		cfg.Server.PublicURL = v
	}
	if v := os.Getenv("OP_PRINTER_ENGINE"); v != "" {
		cfg.Printer.Engine = v
	}
	if v := os.Getenv("OP_PRINTER_NAME"); v != "" {
		cfg.Printer.Name = v
	}
	if v := os.Getenv("OP_PRINTER_RAW_HOST"); v != "" {
		cfg.Printer.RawHost = v
	}
	if v := os.Getenv("OP_DEVICE_ID"); v != "" {
		cfg.Device.ID = v
	}
	if v := os.Getenv("OP_STORE_PATH"); v != "" {
		cfg.Store.Path = v
	}
	if v := os.Getenv("OP_UPLOAD_DIR"); v != "" {
		cfg.Upload.Dir = v
	}
	if v := os.Getenv("OP_CODE_TTL"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			cfg.Upload.CodeTTL = n
		}
	}
}
