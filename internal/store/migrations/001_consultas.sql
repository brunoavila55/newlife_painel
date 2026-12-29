-- Registro de quem foi consultado e quando. Sem CPF, nome ou resposta do MK.
CREATE TABLE consultas (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    criada_em  timestamptz NOT NULL DEFAULT now(),
    origem     text        NOT NULL,
    cd_cliente text,
    duracao_ms bigint      NOT NULL
);

CREATE INDEX consultas_criada_em_idx ON consultas (criada_em);
