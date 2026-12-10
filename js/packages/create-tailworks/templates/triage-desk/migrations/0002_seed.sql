-- Demo data: a few customers, their orders, a small help center and an
-- inbox of tickets for the agent to triage.

INSERT INTO customers (id, name, email, plan, since) VALUES
  ('c_maya',  'Maya Okafor',   'maya@example.com',   'business', '2023-02-11'),
  ('c_tomas', 'Tomás Herrera', 'tomas@example.com',  'pro',      '2025-08-30'),
  ('c_li',    'Li Wei',        'li.wei@example.com', 'free',     '2026-10-02'),
  ('c_sam',   'Sam Reed',      'sam@example.com',    'pro',      '2024-05-19');

INSERT INTO orders (id, customer_id, item, amount_cents, refunded_cents, status, created_at) VALUES
  ('o_1001', 'c_maya',  'Business plan, annual',         120000, 0, 'paid',      '2026-11-01'),
  ('o_1002', 'c_maya',  'Extra seats (5)',                25000, 0, 'paid',      '2026-11-20'),
  ('o_1003', 'c_tomas', 'Pro plan, monthly',               2400, 0, 'paid',      '2026-12-01'),
  ('o_1004', 'c_tomas', 'Pro plan, monthly',               2400, 0, 'paid',      '2026-12-01'),
  ('o_1005', 'c_sam',   'Hardware key (2-pack)',           5800, 0, 'shipped',   '2026-11-28'),
  ('o_1006', 'c_sam',   'Pro plan, monthly',               2400, 0, 'paid',      '2026-11-15');

INSERT INTO kb_articles (id, title, body) VALUES
  ('kb_billing_duplicate', 'Duplicate charges',
   'A duplicate charge happens when a payment is retried after a timeout. Support may refund the duplicate in full without a manager. Refunds reach the card in 5 to 10 business days.'),
  ('kb_refund_policy', 'Refund policy',
   'Monthly plans: refundable within 14 days of the charge. Annual plans: prorated refund within 30 days. Refunds over $500 must be approved by a billing lead. Never refund more than the order amount.'),
  ('kb_shipping', 'Shipping times',
   'Hardware ships within 2 business days. Domestic delivery takes 3 to 5 business days after shipping; tracking is emailed when the order ships.'),
  ('kb_sso', 'Setting up SSO',
   'SSO (SAML and OIDC) is available on the Business plan. Admins configure it under Settings > Security > Single sign-on. Free and Pro plans must upgrade first.'),
  ('kb_export', 'Exporting your data',
   'Any plan can export all data as JSON from Settings > Data > Export. Exports of more than 10 GB are emailed as a download link within an hour.'),
  ('kb_outage', 'Service status and outages',
   'Check status.example.com for incidents. Business customers affected by an outage get a service credit; escalate to the reliability team with the time window.');

INSERT INTO tickets (customer_id, subject, body, created_by, created_at) VALUES
  ('c_tomas', 'Charged twice this month',
   'Hi, my card was charged $24 two times on December 1st for the Pro plan. Can you fix this? Thanks, Tomás',
   'seed', 1796900000000),
  ('c_maya', 'API returning 503s since this morning',
   'Our production integration has been getting 503 errors from the API since about 08:10 UTC. This is blocking our whole team. We are on the Business plan. Please escalate.',
   'seed', 1796903600000),
  ('c_li', 'How do I turn on SSO?',
   'Hello, I would like to set up single sign-on with our Okta. Where do I find it? I cannot see the setting.',
   'seed', 1796907200000),
  ('c_sam', 'Where is my hardware key?',
   'I ordered two hardware keys last week and have not received anything yet. Has it shipped?',
   'seed', 1796910800000);
