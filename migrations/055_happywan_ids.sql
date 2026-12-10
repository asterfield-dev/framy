-- SPDX-License-Identifier: Apache-2.0
-- HappyWan's models took OpenRouter's spelling (alibaba/happywan, not
-- alibaba/happy-wan) in v0.1.0-alpha.27 and its Edit and Extend after it.
-- A run under an old id finds no model in the catalog and loses its "again"
-- in the library, so the runs move to the new ids. v0.1.0-alpha.27 already
-- knows alibaba/happywan and alibaba/happywan-prime; no run has used the old
-- Edit or Extend ids (8 December 2026).
UPDATE job SET model_id = 'alibaba/happywan' WHERE model_id = 'alibaba/happy-wan';
UPDATE job SET model_id = 'alibaba/happywan-prime' WHERE model_id = 'alibaba/happy-wan-prime';
UPDATE job SET model_id = 'alibaba/happywan-edit' WHERE model_id = 'alibaba/happy-wan-edit';
UPDATE job SET model_id = 'alibaba/happywan-edit-prime' WHERE model_id = 'alibaba/happy-wan-edit-prime';
UPDATE job SET model_id = 'alibaba/happywan-extend' WHERE model_id = 'alibaba/happy-wan-extend';
UPDATE job SET model_id = 'alibaba/happywan-extend-prime' WHERE model_id = 'alibaba/happy-wan-extend-prime';
