-- SPDX-License-Identifier: Apache-2.0
--
-- The identity namespace of an OAuth 2.0 provider names the userinfo field its subjects come from too
-- (store.OAuth2Issuer), so a changed field can no longer reach the accounts the old one linked.

SET LOCAL lock_timeout = '10s';

ALTER TABLE oidc_providers DROP CONSTRAINT oidc_providers_issuer_check,
	ADD CONSTRAINT oidc_providers_issuer_check CHECK (length(issuer) BETWEEN 9 AND 600);

-- Linked accounts move with their provider. Where providers disagree on the field, or none is left,
-- nothing says which field an account came from: its link stays behind, unused, and its owner is
-- found by email or created like anyone new.
UPDATE user_identities i SET issuer = i.issuer || '#' || p.claim
FROM (SELECT issuer, min(sub_claim) AS claim FROM oidc_providers WHERE kind = 'oauth2'
	GROUP BY issuer HAVING count(DISTINCT sub_claim) = 1) p
WHERE i.issuer = p.issuer;

UPDATE oidc_providers SET issuer = issuer || '#' || sub_claim WHERE kind = 'oauth2';
