# The image of the example app: Python and one file. The app uses the standard library only.
FROM python:3.15.2-slim

WORKDIR /app
COPY app.py .

# The app needs no rights in its container, so it does not run as root.
# 65534 is the user "nobody".
USER 65534

EXPOSE 8080
CMD ["python", "app.py"]
