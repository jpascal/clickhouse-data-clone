package modules

import (
	"context"
	"crypto/tls"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/jpascal/clickhouse-data-clone/internal/config"
	"github.com/pkg/errors"
)

func Database(databaseConfig config.Database) (*sql.DB, error) {
	return Register[*sql.DB](strings.Join([]string{databaseConfig.Scheme, databaseConfig.Host, databaseConfig.Name, databaseConfig.User}, "/"), func(s string) (*sql.DB, error) {
		opts := &clickhouse.Options{
			Addr:        []string{databaseConfig.Host},
			ReadTimeout: time.Hour * 24,
			Auth: clickhouse.Auth{
				Database: databaseConfig.Name,
				Username: databaseConfig.User,
				Password: databaseConfig.Password,
			},

			ClientInfo: clickhouse.ClientInfo{
				Products: []struct {
					Name    string
					Version string
				}{
					{Name: "data-clone", Version: "0.0.1"},
				},
			},
			Debugf: func(format string, v ...interface{}) {
				fmt.Printf(format, v)
			},
		}
		switch databaseConfig.Scheme {
		case "http":
			opts.Protocol = clickhouse.HTTP
		case "https":
			opts.Protocol = clickhouse.HTTP
			opts.TLS = &tls.Config{}
		case "tls", "tcps", "secure", "clickhouses":
			opts.TLS = &tls.Config{}
		}
		// clickhouse.Open always dials the native protocol; HTTP(S) is only
		// supported by the database/sql driver.
		conn := clickhouse.OpenDB(opts)
		conn.SetConnMaxLifetime(time.Hour * 24)
		if err := conn.PingContext(context.Background()); err != nil {
			_ = conn.Close()
			return nil, errors.Wrap(err, "ping")
		}
		return conn, nil
	})
}
