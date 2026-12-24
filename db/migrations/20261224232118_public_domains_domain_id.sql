-- migrate:up

-- Services point at their hostname through domain_id instead of public_domains
-- pointing back at each kind of service. The hostname lives only in
-- public_domains, so the triggers that built services.public_domain and
-- github_services.public_domain and mirrored them into the registry go away.
-- The create/update functions write the domain row themselves.

drop trigger trg_claim_service_public_domain on public.services;
drop trigger trg_claim_github_service_public_domain on public.github_services;
drop function public.claim_public_domain();

drop trigger trg_set_service_public_domain_insert on public.services;
drop trigger trg_set_service_public_domain_update on public.services;
drop trigger trg_set_github_service_public_domain_insert on public.github_services;
drop trigger trg_set_github_service_public_domain_update on public.github_services;
drop function public.set_service_public_domain_insert();
drop function public.set_service_public_domain_update();
drop function public.set_github_service_public_domain_insert();
drop function public.set_github_service_public_domain_update();

-- public_domains gets its own id. domain stays unique, so a hostname still has
-- one owner across both service tables.
alter table public.public_domains
  add column id uuid not null default gen_random_uuid();

alter table public.public_domains
  drop constraint public_domains_pkey,
  add constraint public_domains_pkey primary key (id),
  add constraint public_domains_domain_key unique (domain);

-- Every service should already have a registry row. Add any that are missing;
-- a hostname that another service already holds fails here instead of being
-- shared.
insert into public.public_domains (domain, service_id)
select s.public_domain, s.id
from public.services s
where not exists (select 1 from public.public_domains d where d.service_id = s.id);

insert into public.public_domains (domain, github_service_id)
select g.public_domain, g.id
from public.github_services g
where not exists (select 1 from public.public_domains d where d.github_service_id = g.id);

alter table public.services
  add column domain_id uuid references public.public_domains(id);

alter table public.github_services
  add column domain_id uuid references public.public_domains(id);

update public.services s
set domain_id = d.id
from public.public_domains d
where d.service_id = s.id;

update public.github_services g
set domain_id = d.id
from public.public_domains d
where d.github_service_id = g.id;

alter table public.services
  alter column domain_id set not null,
  add constraint services_domain_id_key unique (domain_id);

alter table public.github_services
  alter column domain_id set not null,
  add constraint github_services_domain_id_key unique (domain_id);

alter table public.public_domains
  drop constraint public_domains_one_owner,
  drop column service_id,
  drop column github_service_id;

alter table public.services drop column public_domain;
alter table public.github_services drop column public_domain;

-- Deleting a service, directly or through its project, frees its hostname.
create function public.release_public_domain()
  returns trigger
  language plpgsql
  as $function$
begin
  delete from public.public_domains where id = old.domain_id;
  return null;
end;
$function$;

create trigger trg_release_service_public_domain
  after delete on public.services
  for each row
  execute function public.release_public_domain();

create trigger trg_release_github_service_public_domain
  after delete on public.github_services
  for each row
  execute function public.release_public_domain();

-- s.public_domain and g.public_domain in the store's column lists resolve to
-- these. They are stable, so they read the snapshot of the calling statement:
-- selecting public_domain from create_service(...) in one statement can't see
-- the domain row the function just inserted.
create function public.public_domain(public.services)
  returns text
  language sql
  stable
  as $function$
  select d.domain from public.public_domains d where d.id = $1.domain_id
$function$;

create function public.public_domain(public.github_services)
  returns text
  language sql
  stable
  as $function$
  select d.domain from public.public_domains d where d.id = $1.domain_id
$function$;

-- A null p_domain gives the service tc-<id>.tysonjenkins.dev, as the insert
-- trigger did.
create or replace function public.create_service (
  p_project_id uuid,
  p_user_id    text,
  p_name       text,
  p_port       integer default 3000,
  p_image      text    default '',
  p_domain     text    default null
)
  returns public.services
  language plpgsql
  as $function$
declare
  result      public.services;
  v_id        uuid := gen_random_uuid();
  v_domain_id uuid;
begin
  if not exists (
    select 1 from public.projects
    where id = p_project_id
      and user_id = p_user_id
  ) then
    raise exception 'project not found or not owned by user';
  end if;

  insert into public.public_domains (domain)
  values ('tc-' || coalesce(p_domain, v_id::text) || '.tysonjenkins.dev')
  returning id into v_domain_id;

  insert into public.services (id, project_id, name, port, image, domain_id)
  values (v_id, p_project_id, p_name, p_port, p_image, v_domain_id)
  returning * into result;

  return result;
end;
$function$;

-- A null p_domain resets the hostname to tc-<id>.tysonjenkins.dev, as the
-- update trigger did.
create or replace function public.update_service (
  p_id      uuid,
  p_user_id text,
  p_name    text,
  p_image   text,
  p_port    integer,
  p_domain  text
)
  returns public.services
  language plpgsql
  as $function$
declare
  result      public.services;
  v_domain_id uuid;
begin
  select s.domain_id into v_domain_id
  from public.services s
  join public.projects p on p.id = s.project_id
  where s.id = p_id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;

  update public.public_domains
  set domain = 'tc-' || coalesce(p_domain, p_id::text) || '.tysonjenkins.dev'
  where id = v_domain_id;

  update public.services
  set name = p_name,
      image = p_image,
      port = p_port
  where id = p_id
  returning * into result;

  return result;
end;
$function$;

create or replace function public.create_github_service (
  p_project_id           uuid,
  p_github_connection_id uuid,
  p_repo_id              bigint,
  p_user_id              text,
  p_repo_name            text,
  p_name                 text,
  p_root_dir             text,
  p_branch               text,
  p_domain               text    default null,
  p_port                 integer default null
)
  returns public.github_services
  language plpgsql
  set search_path to 'public'
  as $function$
declare
  v_service   public.github_services;
  v_id        uuid := gen_random_uuid();
  v_domain_id uuid;
begin
  if not exists (
    select 1
    from public.projects p
    where p.id = p_project_id
      and p.user_id = p_user_id
  ) then
    raise exception 'Project not found';
  end if;

  if not exists (
    select 1
    from public.github_connections gc
    where gc.id = p_github_connection_id
      and gc.user_id = p_user_id
  ) then
    raise exception 'GitHub connection not found';
  end if;

  insert into public.public_domains (domain)
  values ('tc-' || coalesce(p_domain, v_id::text) || '.tysonjenkins.dev')
  returning id into v_domain_id;

  insert into public.github_services (
    id,
    project_id,
    github_connection_id,
    repo_id,
    repo_name,
    name,
    root_dir,
    branch,
    domain_id,
    port
  )
  values (
    v_id,
    p_project_id,
    p_github_connection_id,
    p_repo_id,
    p_repo_name,
    p_name,
    p_root_dir,
    p_branch,
    v_domain_id,
    p_port
  )
  returning * into v_service;

  return v_service;
end;
$function$;

-- A null p_public_domain keeps the current hostname. The old update trigger
-- prefixed it again on every update, even when it hadn't changed.
create or replace function public.update_github_service (
  p_id            uuid,
  p_user_id       text,
  p_name          text    default null,
  p_port          integer default null,
  p_public_domain text    default null,
  p_branch        text    default 'main'
)
  returns public.github_services
  language plpgsql
  set search_path to 'public'
  as $function$
declare
  v_service   public.github_services;
  v_domain_id uuid;
begin
  select gs.domain_id into v_domain_id
  from public.github_services gs
  join public.projects p
    on p.id = gs.project_id
  where gs.id = p_id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'GitHub service not found';
  end if;

  if p_public_domain is not null then
    update public.public_domains
    set domain = 'tc-' || p_public_domain || '.tysonjenkins.dev'
    where id = v_domain_id;
  end if;

  update public.github_services
  set
    name = coalesce(p_name, name),
    port = coalesce(p_port, port),
    branch = coalesce(p_branch, branch)
  where id = p_id
  returning * into v_service;

  return v_service;
end;
$function$;

-- migrate:down
