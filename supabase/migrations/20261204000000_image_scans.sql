-- SBOM + vulnerability scan results for service images. One row per scan;
-- the backend keeps the latest few per service. service_id points at either
-- services or github_services (service_type says which), so cleanup on delete
-- is done by trigger rather than a foreign key.
create table public.image_scans (
  id              uuid        not null default gen_random_uuid(),
  project_id      uuid        not null references public.projects(id) on delete cascade,
  service_id      uuid        not null,
  service_type    text        not null,
  image           text        not null,
  status          text        not null default 'pending',
  error           text,
  package_count   integer     not null default 0,
  critical_count  integer     not null default 0,
  high_count      integer     not null default 0,
  medium_count    integer     not null default 0,
  low_count       integer     not null default 0,
  unknown_count   integer     not null default 0,
  vulnerabilities jsonb       not null default '[]'::jsonb,
  sbom            jsonb,
  created_at      timestamptz not null default now(),
  started_at      timestamptz,
  completed_at    timestamptz,
  constraint image_scans_pkey primary key (id),
  constraint image_scans_service_type_check check (service_type in ('service', 'github_service')),
  constraint image_scans_status_check check (status in ('pending', 'scanning', 'completed', 'failed'))
);

create index image_scans_service_created_idx on public.image_scans (service_id, created_at desc);
create index image_scans_project_idx on public.image_scans (project_id);

alter table public.image_scans enable row level security;

revoke all on table public.image_scans from anon, authenticated;
grant all on table public.image_scans to service_role;

create or replace function public.delete_image_scans_for_service()
  returns trigger
  language plpgsql
  as $function$
begin
  delete from public.image_scans where service_id = old.id;
  return old;
end;
$function$;

create trigger trg_services_delete_image_scans
  after delete on public.services
  for each row
  execute function public.delete_image_scans_for_service();

create trigger trg_github_services_delete_image_scans
  after delete on public.github_services
  for each row
  execute function public.delete_image_scans_for_service();
