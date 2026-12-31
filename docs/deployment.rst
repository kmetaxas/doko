Kubernetes deployment
=====================

Doko ships as a Helm chart in ``helm/doko``. It deploys the doko server
(REST API and Web UI) as a single container running ``doko serve`` with a
generated configuration file, together with a ServiceAccount, Service and
an optional Ingress. File binaries stay on the filesystem as usual: only
metadata lives in PostgreSQL.

.. code-block:: console

   kubectl create secret generic doko-ollama \
     --from-literal=OLLAMA_API_KEY='<key>'

   helm install doko ./helm/doko \
     --set cnpg.secretName=doko-pg-app \
     --set ollama.apiKeySecret.name=doko-ollama

The chart README (``helm/doko/README.md``) documents every value; the
following points explain the design decisions.

PostgreSQL via CloudNative-PG
-----------------------------

The chart integrates with CloudNative-PG by consuming the standard
``<cluster-name>-app`` secret, whose ``uri`` key holds a complete connection
URI. A ``render-config`` init container substitutes that URI into
``doko.yaml`` at startup, so the database password never appears in a
ConfigMap. An optional ``sslmode`` parameter is appended by the chart, and
``database.migrations`` controls whether schema migrations run on boot.

Storage
-------

Volumes are declared, not assumed. Each entry under ``persistence`` either
binds an existing claim (for example a PVC provisioned by an SMB CSI driver
backed by a Hetzner storage box that a scanner writes into) or asks the chart
to create a PVC. The monitored source paths, managed storage root, and
routing destination in ``config`` must match the declared mount paths.

.. warning::

   Doko's category-first view supports three modes
   (``routing.category_view_mode``): ``symlink``, ``copy``, and ``disabled``.
   Plain CIFS/SMB mounts do not support symlinks, so use ``copy`` when the
   view destination lives on such a share (at the cost of duplicated
   storage). The view is derived and rebuildable at any time with
   ``doko views rebuild``; see :doc:`views`.

OCR tooling
-----------

Doko OCR is exec-based: the ``tesseract`` and ``pdftoppm`` binaries must be
on PATH inside the container. By default an init container installs them
from Debian packages (together with their shared libraries and tessdata)
into a shared volume and configures the doko container's ``PATH``,
``LD_LIBRARY_PATH`` and ``TESSDATA_PREFIX``. Because the binaries are
dynamically linked, the doko image must be glibc-based. If the image ships
tesseract already, the dependency can be disabled with
``tesseract.enabled=false``.

AI providers
------------

Nothing Ollama-related is deployed by the chart. The cloud API key is
supplied as the ``OLLAMA_API_KEY`` environment variable from a Kubernetes
secret; the endpoints and models are part of the rendered ``doko.yaml``.

Ingress
-------

The chart renders a standard ``networking.k8s.io/v1`` Ingress, configurable
for traefik and cert-manager via the ``ingress`` values (class name,
annotations, hosts and TLS).
