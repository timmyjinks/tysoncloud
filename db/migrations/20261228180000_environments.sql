-- migrate:up

-- A project holds environments, and an environment holds services and databases.
-- production is the environment named production, a preview is one with a pull
-- request number in pr, and every other environment was made by the user.

lock table
  public.projects,
  public.environments,
  public.services,
  public.github_services,
  public.databases,
  public.preview_environments,
  public.preview_environment_services
  in access exclusive mode;

-- Nothing has ever used this table. Rows in it would be a surprise, so stop
-- instead of guessing what they mean.
do $$
begin
  if exists (select 1 from public.environments) then
    raise exception 'public.environments already has rows; check them before running this migration';
  end if;
end;
$$;

alter table public.environments
  alter column project_id drop default,
  add column pr integer,
  add constraint environments_namespace_key unique (namespace),
  add constraint environments_project_id_name_key unique (project_id, name),
  add constraint environments_project_id_pr_key unique (project_id, pr);

insert into public.environments (project_id, name, namespace, created_at)
select id, 'production', 'proj-' || id, created_at
from public.projects;

insert into public.environments (id, project_id, name, namespace, pr, created_at)
select id, project_id, name, namespace, pr, created_at
from public.preview_environments;

create function public.create_production_environment()
  returns trigger
  language plpgsql
  as $function$
begin
  insert into public.environments (project_id, name, namespace)
  values (new.id, 'production', 'proj-' || new.id);
  return null;
end;
$function$;

create trigger trg_create_production_environment
  after insert on public.projects
  for each row
  execute function public.create_production_environment();

-- The environment that pull request previews copy. Null means production.
alter table public.projects
  add column preview_base_environment_id uuid references public.environments(id) on delete set null;

-- What runs a GitHub service right now. Null until its next deploy.
alter table public.github_services
  add column commit_sha text;

-- services.environment_id was there but held random ids.
alter table public.services
  alter column environment_id drop default;

alter table public.github_services
  add column environment_id uuid;

alter table public.databases
  add column environment_id uuid;

-- Builds the private domain from the environment. Resources in a preview have
-- -pr-<number> after their name in Kubernetes.
create or replace function public.set_service_private_domain()
  returns trigger
  language plpgsql
  as $function$
declare
  v_environment public.environments;
begin
  select * into v_environment
  from public.environments
  where id = new.environment_id;

  if not found then
    raise exception 'No environment % found', new.environment_id;
  end if;

  new.private_domain := 'svc-' || new.id || coalesce('-pr-' || v_environment.pr, '') || '.' || v_environment.namespace || '.svc.cluster.local';

  return new;
end;
$function$;

create or replace function public.set_github_service_private_domain()
  returns trigger
  language plpgsql
  as $function$
declare
  v_environment public.environments;
begin
  select * into v_environment
  from public.environments
  where id = new.environment_id;

  if not found then
    raise exception 'No environment % found', new.environment_id;
  end if;

  new.private_domain := 'svc-' || new.id || coalesce('-pr-' || v_environment.pr, '') || '.' || v_environment.namespace || '.svc.cluster.local';

  return new;
end;
$function$;

create or replace function public.set_database_private_domain()
  returns trigger
  language plpgsql
  as $function$
declare
  v_environment public.environments;
begin
  select * into v_environment
  from public.environments
  where id = new.environment_id;

  if not found then
    raise exception 'No environment % found', new.environment_id;
  end if;

  new.internal_domain := 'db-' || new.id || coalesce('-pr-' || v_environment.pr, '') || '-rw.' || v_environment.namespace || '.svc.cluster.local';

  return new;
end;
$function$;

drop trigger trg_set_service_private_domain on public.services;
create trigger trg_set_service_private_domain
  before insert or update of environment_id on public.services
  for each row
  execute function public.set_service_private_domain();

drop trigger trg_set_github_service_private_domain on public.github_services;
create trigger trg_set_github_service_private_domain
  before insert or update of environment_id on public.github_services
  for each row
  execute function public.set_github_service_private_domain();

drop trigger trg_set_database_private_domain on public.databases;
create trigger trg_set_database_private_domain
  before insert or update of environment_id on public.databases
  for each row
  execute function public.set_database_private_domain();

-- Names only have to be unique within an environment, so the copies in a preview
-- lose the -pr-<number> that kept them apart from production.
alter table public.services drop constraint services_project_id_name_key;
alter table public.github_services drop constraint github_services_project_id_name_key;
alter table public.databases drop constraint databases_project_id_name_key;

update public.services r
set environment_id = e.id
from public.environments e
where e.project_id = r.project_id
  and e.name = 'production';

update public.github_services r
set environment_id = e.id
from public.environments e
where e.project_id = r.project_id
  and e.name = 'production';

update public.databases r
set environment_id = e.id
from public.environments e
where e.project_id = r.project_id
  and e.name = 'production';

update public.services s
set environment_id = e.id,
    name = regexp_replace(s.name, '-pr-' || e.pr || '$', '')
from public.preview_environment_services m
join public.environments e on e.id = m.preview_environment_id
where m.type = 'service'
  and m.source_service_id = s.id
  and e.project_id = s.project_id;

update public.github_services g
set environment_id = e.id,
    name = regexp_replace(g.name, '-pr-' || e.pr || '$', '')
from public.preview_environment_services m
join public.environments e on e.id = m.preview_environment_id
where m.type = 'github_service'
  and m.source_service_id = g.id
  and e.project_id = g.project_id;

update public.databases d
set environment_id = e.id,
    name = regexp_replace(d.name, '-pr-' || e.pr || '$', '')
from public.preview_environment_services m
join public.environments e on e.id = m.preview_environment_id
where m.type = 'database'
  and m.source_service_id = d.id
  and e.project_id = d.project_id;

alter table public.services
  alter column environment_id set not null,
  add constraint services_environment_id_name_key unique (environment_id, name),
  add constraint services_environment_id_fkey foreign key (environment_id)
    references public.environments(id) on update cascade on delete cascade;

alter table public.github_services
  alter column environment_id set not null,
  add constraint github_services_environment_id_name_key unique (environment_id, name),
  add constraint github_services_environment_id_fkey foreign key (environment_id)
    references public.environments(id) on update cascade on delete cascade;

alter table public.databases
  alter column environment_id set not null,
  add constraint databases_environment_id_name_key unique (environment_id, name),
  add constraint databases_environment_id_fkey foreign key (environment_id)
    references public.environments(id) on update cascade on delete cascade;

-- The hostname a service gets when it doesn't have a custom one.
create function public.generated_domain (
  p_service_id     uuid,
  p_environment_id uuid
)
  returns text
  language sql
  stable
  as $function$
  select 'tc-' || coalesce(
    (
      select 'preview-' || left(replace(p_service_id::text, '-', ''), 8) || '-pr-' || e.pr
      from public.environments e
      where e.id = p_environment_id
        and e.pr is not null
    ),
    p_service_id::text
  ) || '.tysonjenkins.dev'
$function$;

-- Previews already had these hostnames, but only their routes knew.
update public.public_domains d
set domain = public.generated_domain(s.id, s.environment_id)
from public.services s
join public.environments e on e.id = s.environment_id
where d.id = s.domain_id
  and e.pr is not null;

update public.public_domains d
set domain = public.generated_domain(g.id, g.environment_id)
from public.github_services g
join public.environments e on e.id = g.environment_id
where d.id = g.domain_id
  and e.pr is not null;

-- s.namespace and s.kubernetes_name in the store's column lists resolve to
-- these, as s.public_domain does to public_domain(services).
create function public.namespace(public.services)
  returns text
  language sql
  stable
  as $function$
  select e.namespace from public.environments e where e.id = $1.environment_id
$function$;

create function public.namespace(public.github_services)
  returns text
  language sql
  stable
  as $function$
  select e.namespace from public.environments e where e.id = $1.environment_id
$function$;

create function public.namespace(public.databases)
  returns text
  language sql
  stable
  as $function$
  select e.namespace from public.environments e where e.id = $1.environment_id
$function$;

create function public.kubernetes_name(public.services)
  returns text
  language sql
  stable
  as $function$
  select $1.resource_name || coalesce('-pr-' || e.pr, '') from public.environments e where e.id = $1.environment_id
$function$;

create function public.kubernetes_name(public.github_services)
  returns text
  language sql
  stable
  as $function$
  select $1.resource_name || coalesce('-pr-' || e.pr, '') from public.environments e where e.id = $1.environment_id
$function$;

create function public.kubernetes_name(public.databases)
  returns text
  language sql
  stable
  as $function$
  select $1.resource_name || coalesce('-pr-' || e.pr, '') from public.environments e where e.id = $1.environment_id
$function$;

-- The environment to create a resource in: production unless one is given. Null if
-- the project isn't the user's, or if the environment isn't in the project.
create function public.target_environment (
  p_project_id     uuid,
  p_user_id        text,
  p_environment_id uuid
)
  returns uuid
  language sql
  stable
  as $function$
  select e.id
  from public.environments e
  join public.projects p on p.id = e.project_id
  where p.id = p_project_id
    and p.user_id = p_user_id
    and (e.id = p_environment_id or (p_environment_id is null and e.name = 'production'))
$function$;

-- The create functions take the environment last and default it to production.
-- They are dropped first because an overload would make calls without it
-- ambiguous.
drop function public.create_service(uuid, text, text, integer, text, text);
create function public.create_service (
  p_project_id     uuid,
  p_user_id        text,
  p_name           text,
  p_port           integer default 3000,
  p_image          text    default '',
  p_domain         text    default null,
  p_environment_id uuid    default null
)
  returns public.services
  language plpgsql
  as $function$
declare
  result           public.services;
  v_id             uuid := gen_random_uuid();
  v_domain_id      uuid;
  v_environment_id uuid := public.target_environment(p_project_id, p_user_id, p_environment_id);
begin
  if v_environment_id is null then
    raise exception 'project not found or not owned by user';
  end if;

  insert into public.public_domains (domain)
  values (coalesce('tc-' || p_domain || '.tysonjenkins.dev', public.generated_domain(v_id, v_environment_id)))
  returning id into v_domain_id;

  insert into public.services (id, environment_id, name, port, image, domain_id)
  values (v_id, v_environment_id, p_name, p_port, p_image, v_domain_id)
  returning * into result;

  return result;
end;
$function$;

-- A null p_domain resets the hostname to the generated one.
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
  result           public.services;
  v_domain_id      uuid;
  v_environment_id uuid;
begin
  select s.domain_id, s.environment_id into v_domain_id, v_environment_id
  from public.services s
  join public.environments e on e.id = s.environment_id
  join public.projects p on p.id = e.project_id
  where s.id = p_id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;

  update public.public_domains
  set domain = coalesce('tc-' || p_domain || '.tysonjenkins.dev', public.generated_domain(p_id, v_environment_id))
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

drop function public.create_github_service(uuid, uuid, bigint, text, text, text, text, text, text, integer);
create function public.create_github_service (
  p_project_id           uuid,
  p_github_connection_id uuid,
  p_repo_id              bigint,
  p_user_id              text,
  p_repo_name            text,
  p_name                 text,
  p_root_dir             text,
  p_branch               text,
  p_domain               text    default null,
  p_port                 integer default null,
  p_environment_id       uuid    default null
)
  returns public.github_services
  language plpgsql
  set search_path to 'public'
  as $function$
declare
  v_service        public.github_services;
  v_id             uuid := gen_random_uuid();
  v_domain_id      uuid;
  v_environment_id uuid := public.target_environment(p_project_id, p_user_id, p_environment_id);
begin
  if v_environment_id is null then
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
  values (coalesce('tc-' || p_domain || '.tysonjenkins.dev', public.generated_domain(v_id, v_environment_id)))
  returning id into v_domain_id;

  insert into public.github_services (
    id,
    environment_id,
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
    v_environment_id,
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

drop function public.create_database(uuid, text, text, text, integer, integer);
create function public.create_database (
  p_project_id     uuid,
  p_user_id        text,
  p_name           text,
  p_engine         text    default '',
  p_port           integer default 3000,
  p_storage_gb     integer default 2,
  p_environment_id uuid    default null
)
  returns public.databases
  language plpgsql
  as $function$
declare
  result           public.databases;
  v_environment_id uuid := public.target_environment(p_project_id, p_user_id, p_environment_id);
begin
  if v_environment_id is null then
    raise exception 'project not found or not owned by user';
  end if;

  insert into public.databases (environment_id, name, engine, port, storage)
  values (v_environment_id, p_name, p_engine, p_port, p_storage_gb)
  returning * into result;

  return result;
end;
$function$;

-- These found the owner through project_id.
create or replace function public.create_volume(p_service_id uuid, p_user_id text, p_mount_path text, p_storage_gb integer default 10)
 returns volumes
 language plpgsql
as $function$
declare
  result public.volumes;
begin
  if not exists (
    select 1
    from public.services s
    join public.environments e on e.id = s.environment_id
    join public.projects p on p.id = e.project_id
    where s.id = p_service_id
      and p.user_id = p_user_id
  ) then
    raise exception 'service not found or not owned by user';
  end if;

  insert into public.volumes (service_id, mount_path, storage_gb)
  values (p_service_id, p_mount_path, p_storage_gb)
  returning * into result;

  return result;
exception
  when unique_violation then
    raise exception 'service already has a volume';
end;
$function$;

create or replace function public.delete_database(p_id uuid, p_user_id text)
 returns void
 language plpgsql
as $function$
begin
  delete from public.databases s
  using public.environments e, public.projects p
  where s.id = p_id
    and e.id = s.environment_id
    and p.id = e.project_id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'database not found or not owned by user';
  end if;
end;
$function$;

create or replace function public.delete_github_service(p_user_id text, p_id uuid)
 returns void
 language plpgsql
 set search_path to 'public'
as $function$
begin
  delete from public.github_services gs
  using public.environments e, public.projects p
  where gs.id = p_id
    and e.id = gs.environment_id
    and p.id = e.project_id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'GitHub service not found';
  end if;
end;
$function$;

create or replace function public.delete_service(p_id uuid, p_user_id text)
 returns void
 language plpgsql
as $function$
begin
  delete from public.services s
  using public.environments e, public.projects p
  where s.id = p_id
    and e.id = s.environment_id
    and p.id = e.project_id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;
end;
$function$;

create or replace function public.delete_volume(p_service_id uuid, p_user_id text)
 returns void
 language plpgsql
as $function$
begin
  delete from public.volumes v
  using public.services s, public.environments e, public.projects p
  where v.service_id = p_service_id
    and v.service_id = s.id
    and e.id = s.environment_id
    and p.id = e.project_id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'volume not found or not owned by user';
  end if;
end;
$function$;

create or replace function public.update_database(p_id uuid, p_user_id text, p_name text, p_storage_gb integer default 2)
 returns databases
 language plpgsql
as $function$
declare
  result public.databases;
begin
  update public.databases s
  set name = p_name,
      storage = p_storage_gb
  from public.environments e, public.projects p
  where s.id = p_id
    and e.id = s.environment_id
    and p.id = e.project_id
    and p.user_id = p_user_id
  returning s.* into result;

  if not found then
    raise exception 'database not found or not owned by user';
  end if;

  return result;
end;
$function$;

create or replace function public.update_github_service(p_id uuid, p_user_id text, p_name text default null::text, p_port integer default null::integer, p_public_domain text default null::text, p_branch text default 'main'::text)
 returns github_services
 language plpgsql
 set search_path to 'public'
as $function$
declare
  v_service   public.github_services;
  v_domain_id uuid;
begin
  select gs.domain_id into v_domain_id
  from public.github_services gs
  join public.environments e on e.id = gs.environment_id
  join public.projects p on p.id = e.project_id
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

create or replace function public.update_service_status(p_id uuid, p_user_id text, p_status text)
 returns services
 language plpgsql
as $function$
declare
  result public.services;
begin
  update public.services s
  set status = p_status
  from public.environments e, public.projects p
  where s.id = p_id
    and e.id = s.environment_id
    and p.id = e.project_id
    and p.user_id = p_user_id
  returning s.* into result;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;

  return result;
end;
$function$;

-- The environment gives both.
alter table public.services drop column project_id;
alter table public.github_services drop column project_id;
alter table public.databases drop column project_id;
alter table public.projects drop column namespace;

-- Previews are environments now.
drop table public.preview_environment_services;
drop table public.preview_environments;
drop function public.set_preview_environments_updated_at();

-- migrate:down
