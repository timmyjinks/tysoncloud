-- migrate:up

create table public.projects (
  id         uuid                     not null default gen_random_uuid(),
  created_at timestamp with time zone not null default now(),
  name       text                     not null,
  user_id    text                     not null,
  namespace  text                     generated always as ('proj-' || id::text) stored not null,
  constraint projects_pkey primary key (id),
  constraint projects_user_id_name_key unique (user_id, name),
  constraint projects_namespace_key unique (namespace)
);

create table public.environments (
  id         uuid                     not null default gen_random_uuid(),
  project_id uuid                     not null default gen_random_uuid(),
  name       text                     not null,
  namespace  text                     not null,
  created_at timestamp with time zone not null default now(),
  constraint environments_pkey primary key (id),
  constraint environments_project_id_fkey foreign key (project_id) references public.projects(id) on update cascade on delete cascade
);

create table public.services (
  project_id     uuid                     not null,
  port           integer                  not null default 3000,
  image          text                     not null default '',
  created_at     timestamp with time zone not null default now(),
  id             uuid                     not null default gen_random_uuid(),
  name           text                     not null,
  status         text                     not null default 'pending',
  private_domain text                     not null,
  public_domain  text                     not null,
  environment_id uuid                     not null default gen_random_uuid(),
  resource_name  text                     generated always as ('svc-' || id::text) stored not null,
  constraint services_pkey primary key (id),
  constraint services_project_id_name_key unique (project_id, name),
  constraint services_public_domain_key unique (public_domain),
  constraint services_status_check check (status = any (array['failed', 'running', 'stopped', 'pending'])),
  constraint services_project_id_fkey foreign key (project_id) references public.projects(id) on update cascade on delete cascade
);

create table public.databases (
  id              uuid                     not null default gen_random_uuid(),
  project_id      uuid                     not null,
  name            text                     not null,
  engine          text                     not null,
  port            integer                  not null default 5432,
  storage         integer                  not null default 10,
  internal_domain text                     not null,
  created_at      timestamp with time zone not null default now(),
  resource_name   text                     generated always as ('db-' || id::text) stored not null,
  constraint databases_pkey primary key (id),
  constraint databases_project_id_name_key unique (project_id, name),
  constraint databases_project_id_fkey foreign key (project_id) references public.projects(id) on update cascade on delete cascade
);

create table public.volumes (
  id         uuid                     not null default gen_random_uuid(),
  service_id uuid                     not null,
  storage_gb integer                  not null default 10,
  mount_path text                     not null,
  created_at timestamp with time zone not null default now(),
  constraint volumes_pkey primary key (id),
  constraint volumes_service_id_key unique (service_id),
  constraint volumes_service_id_fkey foreign key (service_id) references public.services(id) on delete cascade
);

create table public.github_connections (
  id              uuid                     not null default gen_random_uuid(),
  user_id         text                     not null,
  installation_id bigint                   not null,
  created_at      timestamp with time zone not null default now(),
  constraint github_connections_pkey primary key (id),
  constraint github_connections_installation_id_key unique (installation_id),
  constraint github_connections_user_id_key unique (user_id)
);

create table public.github_services (
  project_id           uuid                     not null,
  port                 integer                  not null default 3000,
  repo_name            text                     not null default '',
  created_at           timestamp with time zone not null default now(),
  id                   uuid                     not null default gen_random_uuid(),
  name                 text                     not null,
  status               text                     not null default 'pending',
  private_domain       text                     not null,
  public_domain        text                     not null,
  repo_id              bigint                   not null,
  github_connection_id uuid,
  root_dir             text                     not null default '/',
  branch               text                     not null default 'main',
  resource_name        text                     generated always as ('svc-' || id::text) stored not null,
  constraint github_services_pkey primary key (id),
  constraint github_services_project_id_name_key unique (project_id, name),
  constraint github_services_public_domain_key unique (public_domain),
  constraint github_services_status_check check (status = any (array['failed', 'building', 'deploying', 'running', 'stopped', 'pending'])),
  constraint github_services_project_id_fkey foreign key (project_id) references public.projects(id) on update cascade on delete cascade,
  constraint github_services_github_connection_id_fkey foreign key (github_connection_id) references public.github_connections(id) on delete set null
);

comment on table public.github_services is 'This is a duplicate of services';

create table public.preview_environments (
  id         uuid                     not null default gen_random_uuid(),
  project_id uuid                     not null,
  name       text                     not null,
  pr         integer                  not null,
  namespace  text                     not null,
  created_at timestamp with time zone not null default now(),
  comment_id bigint,
  updated_at timestamp with time zone not null default now(),
  constraint preview_environments_pkey primary key (id),
  constraint preview_environments_namespace_key unique (namespace),
  constraint preview_environments_project_id_fkey foreign key (project_id) references public.projects(id) on update cascade on delete cascade
);

create table public.preview_environment_services (
  preview_environment_id uuid                     not null,
  type                   text                     not null,
  source_service_id      uuid                     not null,
  created_at             timestamp with time zone not null,
  id                     uuid                     not null default gen_random_uuid(),
  constraint preview_environment_services_pkey primary key (id),
  constraint preview_environment_services_env_type_source_key unique (preview_environment_id, type, source_service_id),
  constraint preview_environment_services_preview_environment_id_fkey foreign key (preview_environment_id) references public.preview_environments(id) on update cascade on delete cascade
);

-- services and github_services both route tc-<name>.tysonjenkins.dev through the
-- same gateway, but each table's UNIQUE (public_domain) only covers itself. This
-- registry holds every claimed public domain so a hostname can have one owner.
create table public.public_domains (
  domain            text primary key,
  service_id        uuid unique references public.services(id) on delete cascade,
  github_service_id uuid unique references public.github_services(id) on delete cascade,
  created_at        timestamp with time zone not null default now(),
  constraint public_domains_one_owner check (num_nonnulls(service_id, github_service_id) = 1)
);

create function public.set_service_private_domain()
  returns trigger
  language plpgsql
  as $function$
declare
  v_namespace text;
begin
  select namespace into v_namespace
  from public.projects
  where id = new.project_id;

  if v_namespace is null then
    raise exception 'No project found for project_id %', new.project_id;
  end if;

  new.private_domain := 'svc-' || new.id || '.' || v_namespace || '.svc.cluster.local';

  return new;
end;
$function$;

create function public.set_github_service_private_domain()
  returns trigger
  language plpgsql
  as $function$
declare
  v_namespace text;
begin
  select namespace into v_namespace
  from public.projects
  where id = new.project_id;

  if v_namespace is null then
    raise exception 'No project found for project_id %', new.project_id;
  end if;

  new.private_domain := 'svc-' || new.id || '.' || v_namespace || '.svc.cluster.local';

  return new;
end;
$function$;

create function public.set_database_private_domain()
  returns trigger
  language plpgsql
  as $function$
declare
  v_namespace text;
begin
  select namespace into v_namespace
  from public.projects
  where id = new.project_id;

  if v_namespace is null then
    raise exception 'No project found for project_id %', new.project_id;
  end if;

  new.internal_domain := 'db-' || new.id || '-rw.' || v_namespace || '.svc.cluster.local';

  return new;
end;
$function$;

create function public.set_service_public_domain_insert()
  returns trigger
  language plpgsql
  as $function$
begin
  if new.public_domain is null then
    new.public_domain := 'tc-' || new.id::text || '.tysonjenkins.dev';
  else
    new.public_domain := 'tc-' || new.public_domain || '.tysonjenkins.dev';
  end if;

  return new;
end;
$function$;

create function public.set_service_public_domain_update()
  returns trigger
  language plpgsql
  as $function$
begin
  if new.public_domain is not null
     and new.public_domain not like 'tc-%.tysonjenkins.dev'
  then
    new.public_domain := 'tc-' || new.public_domain || '.tysonjenkins.dev';
  else
    new.public_domain := 'tc-' || new.id::text || '.tysonjenkins.dev';
  end if;

  return new;
end;
$function$;

create function public.set_github_service_public_domain_insert()
  returns trigger
  language plpgsql
  as $function$
begin
  if new.public_domain is null then
    new.public_domain := 'tc-' || new.id || '.tysonjenkins.dev';
  else
    new.public_domain := 'tc-' || new.public_domain || '.tysonjenkins.dev';
  end if;

  return new;
end;
$function$;

create function public.set_github_service_public_domain_update()
  returns trigger
  language plpgsql
  as $function$
begin
  new.public_domain := 'tc-' || new.public_domain || '.tysonjenkins.dev';

  return new;
end;
$function$;

create function public.set_preview_environments_updated_at()
  returns trigger
  language plpgsql
  as $function$
begin
  new.updated_at = now();
  return new;
end;
$function$;

-- Runs after the BEFORE triggers that build the final tc-... domain.
create function public.claim_public_domain()
  returns trigger
  language plpgsql
  set search_path = ''
  as $function$
begin
  if tg_table_name = 'services' then
    delete from public.public_domains where service_id = new.id;
    insert into public.public_domains (domain, service_id) values (new.public_domain, new.id);
  else
    delete from public.public_domains where github_service_id = new.id;
    insert into public.public_domains (domain, github_service_id) values (new.public_domain, new.id);
  end if;
  return null;
end;
$function$;

create trigger trg_set_service_private_domain
  before insert or update of project_id on public.services
  for each row
  execute function public.set_service_private_domain();

create trigger trg_set_service_public_domain_insert
  before insert on public.services
  for each row
  execute function public.set_service_public_domain_insert();

create trigger trg_set_service_public_domain_update
  before update of public_domain on public.services
  for each row
  execute function public.set_service_public_domain_update();

create trigger trg_claim_service_public_domain
  after insert or update of public_domain on public.services
  for each row
  execute function public.claim_public_domain();

create trigger trg_set_github_service_private_domain
  before insert or update of project_id on public.github_services
  for each row
  execute function public.set_github_service_private_domain();

create trigger trg_set_github_service_public_domain_insert
  before insert on public.github_services
  for each row
  execute function public.set_github_service_public_domain_insert();

create trigger trg_set_github_service_public_domain_update
  before update of public_domain on public.github_services
  for each row
  execute function public.set_github_service_public_domain_update();

create trigger trg_claim_github_service_public_domain
  after insert or update of public_domain on public.github_services
  for each row
  execute function public.claim_public_domain();

create trigger trg_set_database_private_domain
  before insert or update of project_id on public.databases
  for each row
  execute function public.set_database_private_domain();

create trigger trg_preview_environments_updated_at
  before update on public.preview_environments
  for each row
  execute function public.set_preview_environments_updated_at();

create function public.create_service (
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
  result public.services;
begin
  if not exists (
    select 1 from public.projects
    where id = p_project_id
      and user_id = p_user_id
  ) then
    raise exception 'project not found or not owned by user';
  end if;

  insert into public.services (project_id, name, port, image, public_domain)
  values (p_project_id, p_name, p_port, p_image, p_domain)
  returning * into result;

  return result;
end;
$function$;

create function public.update_service (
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
  result public.services;
begin
  update public.services s
  set name = p_name,
      image = p_image,
      port = p_port,
      public_domain = p_domain
  from public.projects p
  where s.id = p_id
    and s.project_id = p.id
    and p.user_id = p_user_id
  returning s.* into result;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;

  return result;
end;
$function$;

create function public.update_service_status (
  p_id      uuid,
  p_user_id text,
  p_status  text
)
  returns public.services
  language plpgsql
  as $function$
declare
  result public.services;
begin
  update public.services s
  set status = p_status
  from public.projects p
  where s.id = p_id
    and s.project_id = p.id
    and p.user_id = p_user_id
  returning s.* into result;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;

  return result;
end;
$function$;

create function public.delete_service (
  p_id      uuid,
  p_user_id text
)
  returns void
  language plpgsql
  as $function$
begin
  delete from public.services s
  using public.projects p
  where s.id = p_id
    and s.project_id = p.id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'service not found or not owned by user';
  end if;
end;
$function$;

create function public.create_volume (
  p_service_id uuid,
  p_user_id    text,
  p_mount_path text,
  p_storage_gb integer default 10
)
  returns public.volumes
  language plpgsql
  as $function$
declare
  result public.volumes;
begin
  if not exists (
    select 1
    from public.services s
    join public.projects p on p.id = s.project_id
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

create function public.delete_volume (
  p_service_id uuid,
  p_user_id    text
)
  returns void
  language plpgsql
  as $function$
begin
  delete from public.volumes v
  using public.services s, public.projects p
  where v.service_id = p_service_id
    and v.service_id = s.id
    and s.project_id = p.id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'volume not found or not owned by user';
  end if;
end;
$function$;

create function public.create_database (
  p_project_id uuid,
  p_user_id    text,
  p_name       text,
  p_engine     text    default '',
  p_port       integer default 3000,
  p_storage_gb integer default 2
)
  returns public.databases
  language plpgsql
  as $function$
declare
  result public.databases;
begin
  if not exists (
    select 1 from public.projects
    where id = p_project_id
      and user_id = p_user_id
  ) then
    raise exception 'project not found or not owned by user';
  end if;

  insert into public.databases (project_id, name, engine, port, storage)
  values (p_project_id, p_name, p_engine, p_port, p_storage_gb)
  returning * into result;

  return result;
end;
$function$;

create function public.update_database (
  p_id         uuid,
  p_user_id    text,
  p_name       text,
  p_storage_gb integer default 2
)
  returns public.databases
  language plpgsql
  as $function$
declare
  result public.databases;
begin
  update public.databases s
  set name = p_name,
      storage = p_storage_gb
  from public.projects p
  where s.id = p_id
    and s.project_id = p.id
    and p.user_id = p_user_id
  returning s.* into result;

  if not found then
    raise exception 'database not found or not owned by user';
  end if;

  return result;
end;
$function$;

create function public.delete_database (
  p_id      uuid,
  p_user_id text
)
  returns void
  language plpgsql
  as $function$
begin
  delete from public.databases s
  using public.projects p
  where s.id = p_id
    and s.project_id = p.id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'database not found or not owned by user';
  end if;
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
  p_port                 integer default null
)
  returns public.github_services
  language plpgsql
  set search_path to 'public'
  as $function$
declare
  v_service public.github_services;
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

  insert into public.github_services (
    project_id,
    github_connection_id,
    repo_id,
    repo_name,
    name,
    root_dir,
    branch,
    public_domain,
    port
  )
  values (
    p_project_id,
    p_github_connection_id,
    p_repo_id,
    p_repo_name,
    p_name,
    p_root_dir,
    p_branch,
    p_domain,
    p_port
  )
  returning * into v_service;

  return v_service;
end;
$function$;

create function public.update_github_service (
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
  v_service public.github_services;
begin
  if not exists (
    select 1
    from public.github_services gs
    join public.projects p
      on p.id = gs.project_id
    where gs.id = p_id
      and p.user_id = p_user_id
  ) then
    raise exception 'GitHub service not found';
  end if;

  update public.github_services
  set
    name = coalesce(p_name, name),
    port = coalesce(p_port, port),
    branch = coalesce(p_branch, branch),
    public_domain = coalesce(p_public_domain, public_domain)
  where id = p_id
  returning * into v_service;

  return v_service;
end;
$function$;

create function public.update_github_service_status (
  p_id     uuid,
  p_status text
)
  returns public.github_services
  language plpgsql
  set search_path to 'public'
  as $function$
declare
  v_service public.github_services;
begin
  update public.github_services
  set status = p_status
  where id = p_id
  returning * into v_service;

  if not found then
    raise exception 'GitHub service not found';
  end if;

  return v_service;
end;
$function$;

create function public.delete_github_service (
  p_user_id text,
  p_id      uuid
)
  returns void
  language plpgsql
  set search_path to 'public'
  as $function$
begin
  delete from public.github_services gs
  using public.projects p
  where gs.id = p_id
    and gs.project_id = p.id
    and p.user_id = p_user_id;

  if not found then
    raise exception 'GitHub service not found';
  end if;
end;
$function$;

-- migrate:down
