-- migrate:up

-- A service with is_public = false has no HTTPRoute. It keeps its
-- public_domains row, so the hostname stays reserved and comes back when the
-- service is made public again.
alter table public.services
  add column is_public boolean not null default true;

alter table public.github_services
  add column is_public boolean not null default true;

-- migrate:down

alter table public.github_services drop column is_public;
alter table public.services drop column is_public;
