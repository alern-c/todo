create table if not exists todos (
    id bigint generated always as identity primary key,
    title text not null check (char_length(btrim(title)) between 1 and 255),
    completed boolean not null default false,
    created_at timestamptz not null default now(),
    updated_at timestamptz not null default now()
);
