-- +goose Up
CREATE TABLE contract_parents (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    code VARCHAR(64) NOT NULL UNIQUE
) ENGINE=InnoDB;

CREATE TABLE contract_children (
    id BIGINT NOT NULL AUTO_INCREMENT PRIMARY KEY,
    parent_id BIGINT NOT NULL,
    FOREIGN KEY (parent_id) REFERENCES contract_parents(id)
) ENGINE=InnoDB;

-- +goose Down
DROP TABLE contract_children;
DROP TABLE contract_parents;
