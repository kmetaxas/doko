0001 — Modular monolith
=======================

Status
   Accepted

Context
-------

Doko is a single-user (or small-team) document management system. A
microservice architecture would add operational complexity, deployment
overhead, and cross-service coordination without a corresponding benefit at
this scale.

Decision
--------

Build a single Go application with clearly separated layers (domain rules,
application services, infrastructure adapters, and three transports). Keep
the dependency rule strict so that business rules never depend on a transport
or a particular provider.

Consequences
------------

- Simpler deployment, testing, and reasoning.
- Interfaces (CLI, REST, Web UI) must share application services to avoid
  duplication.
- Extraction into a public Go library remains possible if external consumers
  appear, but is not done prematurely.
