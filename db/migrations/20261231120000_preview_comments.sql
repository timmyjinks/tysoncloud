-- migrate:up

create table public.preview_comments (
  repo_id    bigint                   not null,
  pr         integer                  not null,
  comment_id bigint                   not null,
  updated_at timestamp with time zone not null default now(),
  constraint preview_comments_pkey primary key (repo_id, pr)
);

-- migrate:down

drop table public.preview_comments;
