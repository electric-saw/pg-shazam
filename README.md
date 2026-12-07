# pg-shazam

Limits:

-   Max 5 ms on proxy

Todo:

-   ~~Adjust parser~~ (done: lexer symbols, enhanced parser, EnhancedRing)
-   ~~Ensure table state on shazam db in all pgs~~ (done: catalog init fails fast if any primary misses it)
-   ~~Distributed kv state~~ (done: HashSet replicado via raft — SetKV/DeleteKV no FSM, hook espelha no store local)
-   ~~Separar error e fatal~~ (done: QueryError → proto3 ErrorResponse; fatal closes connection)
-   ~~Tratar erro de timeout com o pg~~ (done: pool.queryTimeout, cancels query and reports 57014)

https://github.com/mackerelio/go-osstat

## How it works

1. Inicia raft, eleição e sync das informações
2. Inicia conexão com os postgres
3. Synca as informações com os postgres
4. Inicial pool de conexões com os postgres
5. Inicia handler de conexões
6. Inicia o servidor tcp
7. Espera conexões
8. Nova conexão
    1. Comunicação inicial
    2. Validação de autenticação
    3. Pronto para query















https://github.com/alecthomas/participle
https://github.com/tshprecher/antlr_psql/blob/master/antlr4/PostgreSQLLexer.g4
https://github.com/pgcodekeeper/pgcodekeeper/blob/master/apgdiff/antlr-src/SQLParser.g4
https://github.com/postgres/postgres/blob/master/src/backend/parser/gram.y
https://github.com/antlr/grammars-v4
