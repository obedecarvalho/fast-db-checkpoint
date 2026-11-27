# Fast BD Checkpoint

Ferramenta TUI para criar e comparar cópias de tabelas PostgreSQL em desenvolvimento. Cada checkpoint contém uma única tabela e é armazenado no schema `fast_bd_checkpoint` do próprio banco. A criação copia todos os dados e pode consumir espaço considerável.

## Executar

```sh
go run . --host localhost --port 5432 --user usuario --database banco
```

A senha é solicitada sem aparecer no terminal. `--user` e `--database` são obrigatórios. A aplicação usa o comportamento de conexão padrão do driver PostgreSQL; não há configuração de SSL/TLS na interface nesta versão.

O usuário precisa de permissão para criar o schema e suas tabelas, ler as tabelas de origem e criar/remover tabelas no schema da aplicação. Não execute contra um banco no qual não deseje criar esses objetos.

## Navegação

- A interface tem três painéis: schemas e tabelas, checkpoints e resultados. Use Tab ou Shift+Tab para mudar de painel.
- No primeiro painel, use as setas e Enter para expandir ou recolher schemas e selecionar uma tabela. Cada tabela mostra sua quantidade de checkpoints; os schemas começam recolhidos.
- No segundo painel, selecione **Criar checkpoint** ou escolha um checkpoint da lista. Enter em um checkpoint inicia a comparação; selecione depois o estado atual ou outro checkpoint como destino. O checkpoint de origem permanece na lista, mas fica indisponível como destino. Use `d` sobre um checkpoint para excluí-lo após confirmação. Esc volta à etapa anterior.
- No painel de resultados, `z` expande ou restaura o painel; `i`, `d` e `u` ativam ou desativam os filtros de inserções, exclusões e atualizações; esquerda/direita mudam de página e cima/baixo rolam os resultados. `[` e `]` rolam a tabela horizontalmente; `v` alterna para os registros completos, com quebra de linha. Esc fecha a comparação; `q` sai. Esc cancela operações em andamento.

Resultados são apresentados em tabelas por categoria. Atualizações mostram uma linha por coluna alterada, com chave, valor anterior e novo. Os valores usam representação JSON, incluindo `null` e aspas em textos. Cada página contém até 20 registros por categoria.

Tabelas precisam ter chave primária. Mudanças na chave dos registros são apresentadas como exclusão e criação. A comparação exige a mesma estrutura e chave primária nos dois estados e operadores PostgreSQL apropriados para igualdade e ordenação. Alterações em `NULL` são consideradas. A tela de resultados mantém uma transação de leitura aberta para garantir consistência até ser fechada. A associação da origem usa apenas schema e nome.

## Testes

```sh
go test ./...
CHECKPOINT_TEST_DATABASE_URL='postgres://usuario:senha@localhost:5432/banco_teste' go test ./...
```

Os testes de integração criam objetos no banco informado; utilize exclusivamente um banco de testes descartável.
