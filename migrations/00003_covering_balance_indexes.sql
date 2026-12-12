-- +goose Up
-- type, amount and to_account_id's amount make the indexes cover the sums of the
-- account_balances view, which then reads no table rows
DROP INDEX operations_account_date_idx;
DROP INDEX operations_to_account_date_idx;
CREATE INDEX operations_account_date_idx ON operations (account_id, date, type, amount);
CREATE INDEX operations_to_account_date_idx ON operations (to_account_id, date, amount)
WHERE to_account_id IS NOT NULL;

-- +goose Down
DROP INDEX operations_account_date_idx;
DROP INDEX operations_to_account_date_idx;
CREATE INDEX operations_account_date_idx ON operations (account_id, date);
CREATE INDEX operations_to_account_date_idx ON operations (to_account_id, date) WHERE to_account_id IS NOT NULL;
