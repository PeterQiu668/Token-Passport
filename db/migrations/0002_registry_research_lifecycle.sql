BEGIN;

ALTER TABLE provider_registry
  DROP CONSTRAINT provider_registry_lifecycle_check;

ALTER TABLE provider_registry
  ADD CONSTRAINT provider_registry_lifecycle_check
  CHECK (lifecycle IN ('candidate','active','paused','ended','blocked','test_only','paid_baseline'));

COMMENT ON COLUMN provider_registry.lifecycle IS
  'Only active may route. candidate/test_only require verification; paid_baseline/paused/ended/blocked are never free-route candidates.';

COMMIT;
