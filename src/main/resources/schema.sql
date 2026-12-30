CREATE TABLE IF NOT EXISTS cli_definition (
    program varchar(128) NOT NULL,
    version varchar(512) NOT NULL,
    catalog jsonb NOT NULL,
    PRIMARY KEY (program, version)
);
