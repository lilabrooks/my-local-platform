-- The two binaries share this disposable fixture. Its health probe and warm
-- ordinary connections use meter_reader. Only the quota cohort uses this role.
\getenv reader_password METER_READER
CREATE ROLE meter_quota_reader LOGIN PASSWORD :'reader_password';
GRANT CONNECT ON DATABASE meter_demo TO meter_quota_reader;
GRANT USAGE ON SCHEMA public TO meter_quota_reader;
GRANT SELECT ON readings TO meter_quota_reader;
