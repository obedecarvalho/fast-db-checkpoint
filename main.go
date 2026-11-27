package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/jackc/pgx/v5"
	"golang.org/x/term"
)

func main() {
	host := flag.String("host", "localhost", "host PostgreSQL")
	port := flag.Int("port", 5432, "porta PostgreSQL")
	user := flag.String("user", "", "usuário PostgreSQL (obrigatório)")
	database := flag.String("database", "", "banco PostgreSQL (obrigatório)")
	flag.Parse()
	if *user == "" || *database == "" || *port < 1 || *port > 65535 {
		fmt.Fprintln(os.Stderr, "Informe --user e --database e uma porta válida.")
		flag.Usage()
		os.Exit(2)
	}
	fmt.Fprint(os.Stderr, "Senha: ")
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		fatal(err)
	}
	config, err := pgx.ParseConfig("")
	if err != nil {
		fatal(err)
	}
	config.Host, config.Port, config.User, config.Database, config.Password = *host, uint16(*port), *user, *database, string(password)
	for i := range password {
		password[i] = 0
	}
	conn, err := pgx.ConnectConfig(context.Background(), config)
	if err != nil {
		fatal(err)
	}
	defer conn.Close(context.Background())
	db := &store{conn: conn}
	if err = db.init(context.Background()); err != nil {
		fatal(fmt.Errorf("inicialização (é necessário poder criar schema e tabelas): %w", err))
	}
	p := tea.NewProgram(newModel(db, *host+":"+strconv.Itoa(*port)+"/"+*database), tea.WithAltScreen())
	if _, err = p.Run(); err != nil {
		fatal(err)
	}
}

func fatal(err error) { fmt.Fprintln(os.Stderr, "Erro:", err); os.Exit(1) }
