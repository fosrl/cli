## pangolin delete org

Delete an organization

### Synopsis

Permanently delete an organization you own, including its sites, clients,
resources and roles. This cannot be undone.

The organization currently selected in the CLI cannot be deleted; select
another one first with 'pangolin select org'.

```
pangolin delete org [flags]
```

### Options

```
  -h, --help     help for org
      --org ID   Organization ID to delete (prompts for one if omitted)
  -y, --yes      Skip the confirmation prompt (requires --org)
```

### SEE ALSO

* [pangolin delete](pangolin_delete.md)	 - Delete items from the server

