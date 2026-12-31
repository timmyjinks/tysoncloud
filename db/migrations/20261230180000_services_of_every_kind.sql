-- migrate:up

-- services holds what every kind of service has in common, and docker_services,
-- github_services and databases only what their kind adds. Ids, Kubernetes names
-- and hostnames stay the same, so nothing has to be deployed again.

lock table
  public.environments,
  public.services,
  public.github_services,
  public.databases,
  public.volumes,
  public.public_domains
  in access exclusive mode;

drop trigger trg_set_service_private_domain on public.services;
drop trigger trg_set_github_service_private_domain on public.github_services;
drop trigger trg_set_database_private_domain on public.databases;
drop trigger trg_release_service_public_domain on public.services;
drop trigger trg_release_github_service_public_domain on public.github_services;

drop function public.set_service_private_domain();
drop function public.set_github_service_private_domain();
drop function public.set_database_private_domain();
drop function public.release_public_domain();
drop function public.public_domain(public.services);
drop function public.public_domain(public.github_services);
drop function public.namespace(public.github_services);
drop function public.namespace(public.databases);
drop function public.kubernetes_name(public.services);
drop function public.kubernetes_name(public.github_services);
drop function public.kubernetes_name(public.databases);
drop function public.create_service(uuid, text, text, integer, text, text, uuid);
drop function public.update_service(uuid, text, text, text, integer, text);
drop function public.update_service_status(uuid, text, text);
drop function public.delete_service(uuid, text);
drop function public.create_github_service(uuid, uuid, bigint, text, text, text, text, text, text, integer, uuid);
drop function public.update_github_service(uuid, text, text, integer, text, text);
drop function public.update_github_service_status(uuid, text);
drop function public.delete_github_service(text, uuid);
drop function public.create_database(uuid, text, text, text, integer, integer, uuid);
drop function public.update_database(uuid, text, text, integer);
drop function public.delete_database(uuid, text);

alter table public.services
  add column kind text not null default 'docker',
  add column public_domain text,
  add column status_reason text not null default '',
  drop constraint services_environment_id_name_key,
  drop constraint services_status_check,
  drop column resource_name;

update public.services s
set public_domain = d.domain
from public.public_domains d
where d.id = s.domain_id;

create table public.docker_services (
  service_id uuid not null,
  image      text not null default '',
  constraint docker_services_pkey primary key (service_id),
  constraint docker_services_service_id_fkey foreign key (service_id) references public.services(id) on delete cascade
);

insert into public.docker_services (service_id, image)
select id, image from public.services;

alter table public.services
  drop column image,
  drop column domain_id;

insert into public.services (id, environment_id, kind, name, port, status, private_domain, public_domain, is_public, created_at)
select g.id, g.environment_id, 'github', g.name, g.port, g.status, g.private_domain, d.domain, g.is_public, g.created_at
from public.github_services g
join public.public_domains d on d.id = g.domain_id;

insert into public.services (id, environment_id, kind, name, port, status, private_domain, is_public, created_at)
select id, environment_id, 'database', name, port, 'pending', internal_domain, false, created_at
from public.databases;

alter table public.services
  alter column kind drop default,
  add column resource_name text not null
    generated always as (case kind when 'database' then 'db-' else 'svc-' end || id::text) stored,
  add constraint services_kind_check check (kind in ('docker', 'github', 'database')),
  add constraint services_status_check check (status in ('failed', 'building', 'deploying', 'running', 'stopped', 'pending', 'unknown')),
  add constraint services_environment_id_kind_name_key unique (environment_id, kind, name),
  add constraint services_public_domain_key unique (public_domain),
  add constraint services_public_domain_check check (case kind when 'database' then public_domain is null and not is_public else public_domain is not null end);

alter table public.github_services
  drop column resource_name,
  drop column environment_id,
  drop column name,
  drop column port,
  drop column status,
  drop column private_domain,
  drop column is_public,
  drop column domain_id,
  drop column created_at;
alter table public.github_services rename column id to service_id;
alter table public.github_services
  alter column service_id drop default,
  add constraint github_services_service_id_fkey foreign key (service_id) references public.services(id) on delete cascade;
comment on table public.github_services is null;

alter table public.databases
  drop column resource_name,
  drop column environment_id,
  drop column name,
  drop column port,
  drop column internal_domain,
  drop column created_at;
alter table public.databases rename column id to service_id;
alter table public.databases
  alter column service_id drop default,
  add constraint databases_service_id_fkey foreign key (service_id) references public.services(id) on delete cascade;

drop table public.public_domains;

create function public.set_private_domain()
  returns trigger
  language plpgsql
  as $function$
declare
  v_environment public.environments;
  v_copy        text;
begin
  select * into v_environment
  from public.environments
  where id = new.environment_id;

  if not found then
    raise exception 'No environment % found', new.environment_id;
  end if;

  v_copy := coalesce('-pr-' || v_environment.pr, '');
  new.private_domain := case new.kind
    when 'database' then 'db-' || new.id || v_copy || '-rw.'
    else 'svc-' || new.id || v_copy || '.'
  end || v_environment.namespace || '.svc.cluster.local';

  return new;
end;
$function$;

create trigger trg_set_private_domain
  before insert or update of environment_id on public.services
  for each row
  execute function public.set_private_domain();

create function public.kubernetes_name(public.services)
  returns text
  language sql
  stable
  as $function$
  select $1.resource_name || coalesce('-pr-' || e.pr, '') from public.environments e where e.id = $1.environment_id
$function$;

create function public.create_service (
  p_project_id     uuid,
  p_user_id        text,
  p_name           text,
  p_port           integer default 3000,
  p_image          text    default '',
  p_domain         text    default null,
  p_environment_id uuid    default null
)
  returns uuid
  language plpgsql
  as $function$
declare
  v_id             uuid := gen_random_uuid();
  v_environment_id uuid := public.target_environment(p_project_id, p_user_id, p_environment_id);
begin
  if v_environment_id is null then
    raise exception 'project not found or not owned by user';
  end if;

  insert into public.services (id, environment_id, kind, name, port, public_domain)
  values (v_id, v_environment_id, 'docker', p_name, p_port,
    coalesce('tc-' || p_domain || '.tysonjenkins.dev', public.generated_domain(v_id, v_environment_id)));

  insert into public.docker_services (service_id, image)
  values (v_id, p_image);

  return v_id;
end;
$function$;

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
  returns uuid
  language plpgsql
  as $function$
declare
  v_id             uuid := gen_random_uuid();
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

  insert into public.services (id, environment_id, kind, name, port, public_domain)
  values (v_id, v_environment_id, 'github', p_name, p_port,
    coalesce('tc-' || p_domain || '.tysonjenkins.dev', public.generated_domain(v_id, v_environment_id)));

  insert into public.github_services (service_id, github_connection_id, repo_id, repo_name, root_dir, branch)
  values (v_id, p_github_connection_id, p_repo_id, p_repo_name, p_root_dir, p_branch);

  return v_id;
end;
$function$;

create function public.create_database (
  p_project_id     uuid,
  p_user_id        text,
  p_name           text,
  p_engine         text    default '',
  p_port           integer default 3000,
  p_storage_gb     integer default 2,
  p_environment_id uuid    default null
)
  returns uuid
  language plpgsql
  as $function$
declare
  v_id             uuid := gen_random_uuid();
  v_environment_id uuid := public.target_environment(p_project_id, p_user_id, p_environment_id);
begin
  if v_environment_id is null then
    raise exception 'project not found or not owned by user';
  end if;

  insert into public.services (id, environment_id, kind, name, port, is_public)
  values (v_id, v_environment_id, 'database', p_name, p_port, false);

  insert into public.databases (service_id, engine, storage)
  values (v_id, p_engine, p_storage_gb);

  return v_id;
end;
$function$;

create function public.owned_service (
  p_id      uuid,
  p_user_id text,
  p_kind    text
)
  returns public.services
  language plpgsql
  stable
  as $function$
declare
  result public.services;
begin
  select s.* into result
  from public.services s
  join public.environments e on e.id = s.environment_id
  join public.projects p on p.id = e.project_id
  where s.id = p_id
    and s.kind = p_kind
    and p.user_id = p_user_id;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;

  return result;
end;
$function$;

-- A null p_domain resets the hostname to the generated one.
create function public.update_service (
  p_id      uuid,
  p_user_id text,
  p_name    text,
  p_image   text,
  p_port    integer,
  p_domain  text
)
  returns uuid
  language plpgsql
  as $function$
declare
  v_service public.services := public.owned_service(p_id, p_user_id, 'docker');
begin
  update public.services
  set name = p_name,
      port = p_port,
      public_domain = coalesce('tc-' || p_domain || '.tysonjenkins.dev', public.generated_domain(p_id, v_service.environment_id))
  where id = p_id;

  update public.docker_services
  set image = p_image
  where service_id = p_id;

  return p_id;
end;
$function$;

-- Null keeps the current value.
create function public.update_github_service (
  p_id            uuid,
  p_user_id       text,
  p_name          text    default null,
  p_port          integer default null,
  p_public_domain text    default null,
  p_branch        text    default 'main'
)
  returns uuid
  language plpgsql
  as $function$
begin
  perform public.owned_service(p_id, p_user_id, 'github');

  update public.services
  set name = coalesce(p_name, name),
      port = coalesce(p_port, port),
      public_domain = coalesce('tc-' || p_public_domain || '.tysonjenkins.dev', public_domain)
  where id = p_id;

  update public.github_services
  set branch = coalesce(p_branch, branch)
  where service_id = p_id;

  return p_id;
end;
$function$;

create function public.update_database (
  p_id         uuid,
  p_user_id    text,
  p_name       text,
  p_storage_gb integer default 2
)
  returns uuid
  language plpgsql
  as $function$
begin
  perform public.owned_service(p_id, p_user_id, 'database');

  update public.services
  set name = p_name
  where id = p_id;

  update public.databases
  set storage = p_storage_gb
  where service_id = p_id;

  return p_id;
end;
$function$;

create function public.delete_service (
  p_id      uuid,
  p_user_id text,
  p_kind    text
)
  returns void
  language plpgsql
  as $function$
begin
  perform public.owned_service(p_id, p_user_id, p_kind);

  delete from public.services
  where id = p_id;
end;
$function$;

create or replace function public.create_volume(p_service_id uuid, p_user_id text, p_mount_path text, p_storage_gb integer default 10)
 returns volumes
 language plpgsql
as $function$
declare
  result public.volumes;
begin
  perform public.owned_service(p_service_id, p_user_id, 'docker');

  insert into public.volumes (service_id, mount_path, storage_gb)
  values (p_service_id, p_mount_path, p_storage_gb)
  returning * into result;

  return result;
exception
  when unique_violation then
    raise exception 'service already has a volume';
end;
$function$;

-- migrate:down
