# An application managed by ProaCD

`app-repo/` is what goes in the repository of the application: a `Dockerfile` that writes its version in the page it
serves, and the templates in `proacd/` (Helm syntax, no `Chart.yaml`). ProaCD keeps the values and the version of
each environment in the configuration repository, an empty repository that you connect to the hub.

See the guide of the managed repository in the documentation for how to create the application and promote it.
